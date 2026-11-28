package graphql

import (
	"fmt"
	"strings"

	"github.com/apimgr/gitignore/src/common/theme"
)

// ThemeCSS renders the GraphiQL theme from the shared project color palettes.
func ThemeCSS() string {
	var css strings.Builder
	writePalette := func(selector string, palette theme.ThemePalette, buttonText string) {
		fmt.Fprintf(&css, `%s .graphiql-container { background: %s; color: %s; }
%s .graphiql-container .CodeMirror { background: %s; color: %s; direction: ltr; }
%s .graphiql-container .CodeMirror-gutters { background: %s; border-inline-end: 1px solid %s; }
%s .graphiql-container .result-window { background: %s; color: %s; }
%s .graphiql-container .execute-button { background: %s; color: %s; }
%s .graphiql-container .toolbar-button { background: %s; color: %s; border: 1px solid %s; }
`, selector, palette.Background, palette.Foreground,
			selector, palette.Background, palette.Foreground,
			selector, palette.SurfaceAlt, palette.Surface,
			selector, palette.Background, palette.Foreground,
			selector, palette.Success, buttonText,
			selector, palette.Surface, palette.Foreground, palette.Border)
	}
	writePalette("html.theme-dark", theme.ThemePaletteDark, theme.ThemePaletteDark.Background)
	writePalette("html.theme-light", theme.ThemePaletteLight, theme.ThemePaletteLight.Foreground)
	writePalette("html.theme-auto", theme.ThemePaletteDark, theme.ThemePaletteDark.Background)
	css.WriteString(`@media (prefers-color-scheme: light) {
`)
	writePalette("html.theme-auto", theme.ThemePaletteLight, theme.ThemePaletteLight.Foreground)
	css.WriteString("}\n")
	css.WriteString(`html:has(.graphiql-root), body:has(.graphiql-root) { overflow-x: clip; }
.graphiql-root { direction: ltr; inline-size: 100%; min-inline-size: 0; max-inline-size: 100%; overflow: clip; contain: paint; }
.graphiql-root .graphiql-container { direction: ltr; inline-size: 100%; min-inline-size: 0; max-inline-size: 100%; }
.graphiql-container button, .graphiql-container a[role="button"] { min-inline-size: var(--tap-target); min-block-size: var(--tap-target); }
.graphiql-container a { display: inline-flex; min-block-size: var(--tap-target); align-items: center; }
.graphiql-container .graphiql-logo-link { color: var(--color-text) !important; }
.graphiql-container .CodeMirror .cm-comment { color: var(--color-text) !important; }
.graphiql-container textarea { max-inline-size: 100%; }
.graphiql-container .CodeMirror { min-inline-size: 0; max-inline-size: 100%; }
.graphiql-container .CodeMirror-scroll { overflow: auto; }
`)
	return css.String()
}
