package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
)

func TestAuthenticatedPowerUsesInjectedAction(t *testing.T) {
	_, path := testAPI(t)
	for _, fail := range []bool{false, true} {
		var calls []bool
		h := NewAPI(path, func() (agentproto.Health, error) { return agentproto.Health{}, errors.New("private health detail") }, func(reboot bool) error {
			calls = append(calls, reboot)
			if fail {
				return errors.New("private power detail")
			}
			return nil
		})
		for i, route := range []string{"/shutdown", "/reboot"} {
			r := httptest.NewRequest("POST", route, nil)
			r.Header.Set("Authorization", "Bearer test-token")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			want := 202
			if fail {
				want = 500
			}
			if w.Code != want || len(calls) != i+1 || calls[i] != (i == 1) || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("%s: %d %s, calls %v", route, w.Code, w.Body, calls)
			}
		}
		r := httptest.NewRequest("GET", "/health", nil)
		r.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 500 || !strings.Contains(w.Body.String(), "health_failed") || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("health = %d %s", w.Code, w.Body)
		}
	}
}

func TestAuthorizationRejectsCorruptAndMissingTokenFiles(t *testing.T) {
	h, path := testAPI(t)
	for _, raw := range []string{"not hex", "00"} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/health", nil)
		r.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "unpaired") {
			t.Fatalf("corrupt token = %d %s", w.Code, w.Body)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/health", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatalf("missing token = %d", w.Code)
	}
	for _, headers := range [][]string{{"Basic test-token"}, {"Bearer "}, {"Bearer test-token", "Bearer test-token"}} {
		r := httptest.NewRequest("GET", "/health", nil)
		for _, header := range headers {
			r.Header.Add("Authorization", header)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("authorization %v = %d", headers, w.Code)
		}
	}
}

func TestServiceStopsBeforeDiscoveryWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := serve(ctx, "test", "missing"); err != nil {
		t.Fatal(err)
	}
}
