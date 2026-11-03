package identity

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
)

type Mode string

const ModeServeSocket Mode = "serve-socket"

type humanKey struct{}

func HumanFrom(ctx context.Context) (string, bool) {
	login, ok := ctx.Value(humanKey{}).(string)
	return login, ok && login != ""
}

func Middleware(owner string, hubURL string, mode Mode) func(http.Handler) http.Handler {
	u, err := url.Parse(hubURL)
	valid := err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.Contains(hubURL, "#")
	origin := ""
	if valid {
		origin = u.Scheme + "://" + u.Host
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !valid || mode != ModeServeSocket {
				Error(w, http.StatusServiceUnavailable, "identity_unavailable", "Identity configuration is unavailable")
				return
			}
			if r.Host != "localhost" {
				Error(w, http.StatusForbidden, "invalid_host", "Unexpected request host")
				return
			}
			pairingComplete := r.Method == http.MethodPost && r.URL.Path == "/api/v1/pairing/complete"
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
				origins := r.Header.Values("Origin")
				if !(pairingComplete && len(origins) == 0) && (len(origins) != 1 || origins[0] != origin) {
					Error(w, http.StatusForbidden, "invalid_origin", "A matching Origin is required")
					return
				}
			}
			if pairingComplete {
				next.ServeHTTP(w, r)
				return
			}
			logins := r.Header.Values("Tailscale-User-Login")
			if len(logins) != 1 || strings.TrimSpace(logins[0]) == "" || strings.TrimSpace(logins[0]) != logins[0] || strings.ContainsAny(logins[0], ",\r\n") {
				Error(w, http.StatusUnauthorized, "identity_required", "Tailscale identity is required")
				return
			}
			if owner != "" && logins[0] != owner {
				Error(w, http.StatusForbidden, "owner_required", "Only the recorded owner is allowed")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), humanKey{}, logins[0])))
		})
	}
}

func Error(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}}); err != nil {
		log.Printf("Write error response: %v", err)
	}
}
