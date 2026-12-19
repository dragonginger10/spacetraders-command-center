package web

import (
	"net/http"
	"net/url"
)

// requireAuth rejects requests without the proxy's auth header, except /healthz.
func (s *server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" && !s.Config.AuthDisabled && r.Header.Get(s.Config.AuthHeader) == "" {
			http.Error(w, "Authentication required.", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// user is the signed-in user's name for display.
func (s *server) user(r *http.Request) string {
	if s.Config.AuthDisabled {
		return "local"
	}
	return r.Header.Get(s.Config.AuthHeader)
}

// sameOrigin blocks cross-site state-changing requests. Requests that carry
// neither Sec-Fetch-Site nor Origin (non-browser clients) pass.
func (s *server) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !sameOriginOK(r) {
				http.Error(w, "Cross-site request rejected.", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sameOriginOK(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}
