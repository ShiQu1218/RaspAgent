package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/agent/winfiles"
	"github.com/ShiQu1218/RaspAgent/internal/agent/winmetrics"
	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
)

func NewAPI(tokenPath string, health func() (agentproto.Health, error), power func(bool) error) http.Handler {
	mux := http.NewServeMux()
	files := winfiles.NewHandler(filepath.Join(filepath.Dir(tokenPath), "shares.json"))
	for _, path := range []string{"/files", "/files/content", "/files/folder", "/files/archive", "/shares", "/browse", "/browse/folder"} {
		mux.Handle(path, files)
	}
	mux.Handle("/clipboard", session.NewPipeClient().Relay())
	mux.Handle("/lock", session.NewPipeClient().Relay())
	mux.Handle("/engine-host/", session.NewPipeClient().Relay())
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 800*time.Millisecond)
		defer cancel()
		snapshot, err := winmetrics.Collect(ctx)
		if err != nil {
			log.Printf("Collect Agent metrics: %v", err)
			apiError(w, 503, "metrics_unavailable", "Agent metrics are unavailable")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(snapshot); err != nil {
			log.Printf("Write Agent metrics: %v", err)
		}
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		h, err := health()
		if err != nil {
			apiError(w, 500, "health_failed", "Agent health is unavailable")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(h); err != nil {
			log.Printf("Write health: %v", err)
		}
	})
	for _, route := range []struct {
		path   string
		reboot bool
	}{{"/shutdown", false}, {"/reboot", true}} {
		mux.HandleFunc("POST "+route.path, func(w http.ResponseWriter, r *http.Request) {
			if err := power(route.reboot); err != nil {
				log.Printf("Power action failed: %v", err)
				apiError(w, 500, "power_failed", "Power action failed")
				return
			}
			w.WriteHeader(http.StatusAccepted)
		})
	}
	mux.HandleFunc("POST /sleep", func(w http.ResponseWriter, r *http.Request) {
		if err := sleepPC(); err != nil {
			log.Printf("Sleep action failed: %v", err)
			apiError(w, 500, "power_failed", "Sleep action failed")
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		token := ""
		if len(headers) == 1 && strings.HasPrefix(headers[0], "Bearer ") {
			token = strings.TrimPrefix(headers[0], "Bearer ")
		}
		if token == "" {
			apiError(w, 401, "token_required", "A valid bearer token is required")
			return
		}
		data, err := os.ReadFile(tokenPath)
		if err != nil {
			apiError(w, 503, "unpaired", "Agent token is unavailable")
			return
		}
		expected, err := hex.DecodeString(string(data))
		if err != nil || len(expected) != sha256.Size {
			apiError(w, 503, "unpaired", "Agent token is unavailable")
			return
		}
		sum := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(sum[:], expected) != 1 {
			apiError(w, 401, "token_required", "A valid bearer token is required")
			return
		}
		if !session.ChatWriteDeadline(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func apiError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}}); err != nil {
		log.Printf("Write Agent error: %v", err)
	}
}
