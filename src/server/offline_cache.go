package server

import (
	"net/http"

	"github.com/apimgr/gitignore/src/common/i18n"
)

func (s *Server) offlineCacheVariant(r *http.Request, data PageData, status int) string {
	if s == nil || r == nil || r.Method != http.MethodGet || status != http.StatusOK || !data.OfflineCachePublic || data.PrivateCache {
		return ""
	}
	if len(ownerCookies(r)) != 0 || s.isTorRequest(r) || isI2PHost(r.Host) {
		return ""
	}
	for _, name := range []string{flashCookieName, dismissedAnnouncementsCookie} {
		if _, err := r.Cookie(name); err == nil {
			return ""
		}
	}

	consentValue := "u0"
	if consent, valid := readConsent(r); valid {
		consentValue = "v" + boolBit(consent.Essential) + boolBit(consent.Preferences) + boolBit(consent.Analytics)
	}
	if cookie, err := r.Cookie("ccpa_opt_out"); err == nil && cookie.Value == "true" {
		consentValue += "1"
	} else {
		consentValue += "0"
	}

	return data.Theme + "." + i18n.LangFromContext(r.Context()) + "." + consentValue
}

func boolBit(value bool) string {
	if value {
		return "1"
	}
	return "0"
}
