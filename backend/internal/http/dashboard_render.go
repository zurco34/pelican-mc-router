package api

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/notifications"
)

//go:embed templates/*.html static/*.css static/*.js
var dashboardAssets embed.FS

func asset(name string) string {
	data, err := dashboardAssets.ReadFile("static/" + name)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// Only compile-time assets enter trusted contexts. Hashes allow these exact
// bytes in private HTML without permitting arbitrary inline scripts or styles.
func contentHash(source string) string {
	sum := sha256.Sum256([]byte(source))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func dashboardLayout() (*template.Template, string) {
	css, initJS, js := asset("dashboard.css"), asset("theme-init.js"), asset("theme.js")+asset("dashboard.js")+asset("server-editor.js")+asset("discovery.js")+asset("diagnostics.js")+asset("credential-context.js")+asset("configuration.js")+asset("history.js")+asset("notifications.js")+asset("dns.js")+asset("public_settings.js")+asset("panels.js")
	csp := "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; " +
		"form-action 'none'; connect-src 'self'; style-src " + contentHash(css) +
		"; script-src " + contentHash(initJS) + " " + contentHash(js)
	layout := template.New("dashboard").Funcs(template.FuncMap{
		"notificationEvents":   notifications.Events,
		"notificationSelected": slices.Contains[[]notifications.Event, notifications.Event],
		"json":                 func(value any) string { raw, _ := json.Marshal(value); return string(raw) },
		"join":                 func(values []string) string { return strings.Join(values, ", ") },
		"string":               func(value any) string { return fmt.Sprint(value) },
		"validTime": func(value any) bool {
			switch v := value.(type) {
			case time.Time:
				return !v.IsZero()
			case *time.Time:
				return v != nil && !v.IsZero()
			default:
				return false
			}
		},
		"joinIDs": func(ids []int) string {
			values := make([]string, 0, len(ids))
			for _, id := range ids {
				values = append(values, strconv.Itoa(id))
			}
			return strings.Join(values, ", ")
		},
		"discoveryReason": discovery.ReasonText,
		"monitorReason":   monitoring.ReasonText,
		"destination":     func(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) },
		"styles":          func() template.CSS { return template.CSS(css) },
		"publicTheme":     func() template.JS { return template.JS(asset("theme.js")) },
		"publicDuration":  func(seconds *int64) string { return (time.Duration(*seconds) * time.Second).String() },
		"themeInit":       func() template.JS { return template.JS(initJS) },
		"scripts":         func() template.JS { return template.JS(js) },
		"label":           func(v string) string { return strings.ReplaceAll(v, "_", " ") },
		"yesNo": func(v *bool) string {
			if v == nil {
				return "Unknown"
			}
			if *v {
				return "Yes"
			}
			return "No"
		},
	})
	return template.Must(layout.ParseFS(dashboardAssets, "templates/*.html")), csp
}

var dashboardTemplate, dashboardCSP = dashboardLayout()

func renderDashboard(w http.ResponseWriter, status int, model dashboardPageModel) {
	var buffer bytes.Buffer
	if err := dashboardTemplate.ExecuteTemplate(&buffer, "dashboard.html", model); err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "dashboard rendering unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", dashboardCSP)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = buffer.WriteTo(w)
}
