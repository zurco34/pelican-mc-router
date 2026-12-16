package api

import (
	"net/http"
	"net/url"
	"strings"
)

// Legacy bearer clients do not send browser metadata and remain compatible.
// Browsers, including those authenticated by an SSO proxy, must use our custom
// header: cross-origin forms cannot set it and we do not authorize CORS.
func allowBrowserMutation(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
	deny := site == "cross-site" || site == "same-site"
	if origin != "" {
		u, err := url.Parse(origin)
		// Compare the public authority, without trusting forwarded headers. TLS
		// may terminate at the explicitly deployed authentication proxy.
		deny = deny || err != nil || u == nil
		if !deny {
			deny = (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, r.Host) || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != ""
		}
	}
	if deny || ((origin != "" || site != "") && r.Header.Get(dashboardCSRFHeader) != "1") {
		writeJSONError(w, http.StatusForbidden, "same-origin CSRF header required")
		return false
	}
	return true
}
