package middleware

import (
	"net/http"
	"strings"
)

var (
	corsMethods = strings.Join([]string{"GET", "POST", "PATCH", "PUT", "DELETE", "OPTIONS"}, ", ")
	// corsHeaders lists every request header a browser client sends:
	// X-Acting-Staff-Id on acting POS routes, If-None-Match to revalidate
	// the menu and POS bundle.
	corsHeaders = strings.Join([]string{
		"Authorization", "Content-Type", "Idempotency-Key", "X-Request-ID",
		actingStaffHeader, "If-None-Match",
	}, ", ")
	corsExposed = strings.Join([]string{"X-Request-ID", "Idempotent-Replay", "ETag"}, ", ")
)

// CORS answers preflights and sets the CORS headers. Credentials (the
// refresh cookie) are allowed only for an explicitly listed origin: browsers
// refuse them with a wildcard, and a wildcard must never receive them.
func CORS(allowedOrigins []string) func(http.Handler) http.Handler {
	allowAll := len(allowedOrigins) == 1 && allowedOrigins[0] == "*"
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			switch {
			case origin == "":
			case allowAll:
				w.Header().Set("Access-Control-Allow-Origin", "*")
			case allowed[origin]:
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
			}

			w.Header().Set("Access-Control-Allow-Methods", corsMethods)
			w.Header().Set("Access-Control-Allow-Headers", corsHeaders)
			w.Header().Set("Access-Control-Expose-Headers", corsExposed)
			w.Header().Set("Access-Control-Max-Age", "300")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
