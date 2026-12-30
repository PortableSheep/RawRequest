package app

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// serviceHealth lets a client tell this build's service from another one.
type serviceHealth struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// withAccessControl guards the service, which can read files, send requests
// and reveal vault secrets. Every call needs the token; browsers must also
// come from the app's own pages, and the Host check stops DNS rebinding.
func withAccessControl(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && local.IP.IsLoopback() && !isLoopbackHost(r.Host) {
			http.Error(w, "unexpected Host header", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if !isAppOrigin(origin) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			h.Set("Access-Control-Allow-Private-Network", "true")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		given, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if given == "" && r.URL.Path == "/v1/events" {
			given = r.URL.Query().Get("token") // EventSource cannot set headers
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(given), []byte(token)) != 1 {
			http.Error(w, "missing or wrong service token", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// isAppOrigin accepts the Wails webview (wails://wails on macOS and Linux,
// http://wails.localhost on Windows) and local dev servers.
func isAppOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	switch u.Scheme {
	case "wails":
		return host == "wails" || host == "wails.localhost"
	case "http", "https":
		return host == "wails.localhost" || isLoopbackHost(host)
	}
	return false
}
