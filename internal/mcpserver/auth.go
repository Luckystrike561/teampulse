package mcpserver

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// RequireBearerToken refuses with 401 every request whose Authorization
// header is not "Bearer <token>".
func RequireBearerToken(token string, next http.Handler) http.Handler {
	want := []byte(token)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !isBearer || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="teampulse"`)
			http.Error(w, "invalid or missing bearer token", http.StatusUnauthorized)

			return
		}

		next.ServeHTTP(w, r)
	})
}
