package hud

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// The HUD drives a real desktop, so a web page in the user's browser must not
// be able to call it. Three checks run on every /api and /ws request:
//
//  1. Host: without an API token, the request must name this computer by a
//     loopback name, an IP address, the configured listen host or the host of
//     an allowed origin. This stops DNS rebinding, where a website points its
//     own domain at 127.0.0.1 so its page counts as same-origin.
//  2. Origin: a browser request must come from the HUD's own host, from a
//     loopback origin, or from an origin listed in AllowedOrigins. Requests
//     without an Origin header (CLI, SDKs, the native pill) pass this check.
//  3. Token: when ACTILO_API_TOKEN is set, the request must carry it as
//     "Authorization: Bearer <token>" or "?token=<token>".

// hostAllowed reports whether the Host header may address this server. An IP
// address is safe: rebinding needs a domain name the attacker controls. With
// an API token the check is not needed, because a rebound page has no token.
func (s *Server) hostAllowed(r *http.Request) bool {
	if s.cfg.APIToken != "" {
		return true
	}
	host := strings.Trim(hostOnly(r.Host), "[]")
	if host == "" {
		return false
	}
	if isLoopbackHost(host) || net.ParseIP(host) != nil {
		return true
	}
	if strings.EqualFold(host, hostOnly(s.cfg.ListenAddr)) {
		return true
	}
	for _, o := range s.cfg.AllowedOrigins {
		if u, err := url.Parse(o); err == nil && strings.EqualFold(u.Hostname(), host) {
			return true
		}
	}
	return false
}

func (s *Server) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, o := range s.cfg.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(o, "/"), strings.TrimRight(origin, "/")) {
			return true
		}
	}
	// A loopback page may call a loopback HUD (for example the pill on
	// another local port), but never a page from a real website.
	return isLoopbackHost(u.Hostname()) && isLoopbackHost(hostOnly(r.Host))
}

func (s *Server) tokenOK(r *http.Request) bool {
	want := s.cfg.APIToken
	if want == "" {
		return true
	}
	got := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		got = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	} else {
		got = r.URL.Query().Get("token")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// guard wraps the API routes with the host, origin and token checks. Static HUD
// files and /healthz stay public so the page can load and ask for a token.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		protected := strings.HasPrefix(p, "/api/") || p == "/ws"
		if protected {
			if !s.hostAllowed(r) {
				http.Error(w, "host not allowed: use localhost or an IP address, add the origin to ACTILO_ALLOWED_ORIGINS, or set ACTILO_API_TOKEN", http.StatusForbidden)
				return
			}
			if !s.originAllowed(r) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			if !s.tokenOK(r) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="actilo"`)
				http.Error(w, "missing or wrong API token", http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !protected {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func isLoopbackHost(h string) bool {
	h = strings.Trim(strings.ToLower(h), "[]")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
