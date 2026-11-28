package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	graphiqltheme "github.com/apimgr/gitignore/src/graphql"
	"github.com/apimgr/gitignore/src/swagger"
)

func (s *Server) generatedCSS(name string) (string, bool) {
	switch name {
	case "runtime.css":
		duration, warningDuration := 3000, 5000
		if cfg := s.currentConfig(); cfg != nil {
			duration = cfg.Server.Notifications.WebUI.Duration
			warningDuration = cfg.Server.Notifications.WebUI.WarningDuration
		}
		return fmt.Sprintf("@layer tokens { :root { --toast-duration: %dms; --toast-duration-warning: %dms; } }\n", duration, warningDuration), true
	case "swagger-theme.css":
		return swagger.ThemeCSS(), true
	case "graphql-theme.css":
		return graphiqltheme.ThemeCSS(), true
	default:
		return "", false
	}
}

func (s *Server) generatedCSSPath(r *http.Request, name string, css string) string {
	stamp := strings.Trim(accentETag(css), `"`)
	return s.requestPath(r, "/static/css/"+name+"?v="+stamp)
}

func (s *Server) serveGeneratedCSS(w http.ResponseWriter, r *http.Request, css string) {
	etag := accentETag(css)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = io.WriteString(w, css)
}
