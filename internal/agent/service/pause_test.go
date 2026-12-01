package service

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestPausableRejectsWhilePaused(t *testing.T) {
	var paused atomic.Bool
	h := pausable(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), &paused)
	for _, tc := range []struct {
		paused bool
		want   int
	}{{false, 204}, {true, 503}, {false, 204}} {
		paused.Store(tc.paused)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/health", nil))
		if w.Code != tc.want {
			t.Fatalf("paused=%v: got %d, want %d", tc.paused, w.Code, tc.want)
		}
	}
}
