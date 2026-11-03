package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/agentproto"
)

func testAPI(t *testing.T) (http.Handler, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token.sha256")
	sum := sha256.Sum256([]byte("test-token"))
	if err := os.WriteFile(file, []byte(hex.EncodeToString(sum[:])), 0600); err != nil {
		t.Fatal(err)
	}
	return NewAPI(file, func() (agentproto.Health, error) {
		return agentproto.Health{AgentVersion: "test", Protocol: agentproto.ProtocolVersion}, nil
	}, func(bool) error { t.Fatal("power action without authorization"); return nil }), file
}
func TestAgentRejectsMissingToken(t *testing.T) {
	h, _ := testAPI(t)
	for _, path := range []string{"/health", "/shutdown", "/reboot"} {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
}

func TestAgentEngineHostRequiresToken(t *testing.T) {
	h, _ := testAPI(t)
	for _, path := range []string{"/engine-host/start", "/engine-host/command", "/engine-host/proxy/test/models"} {
		for _, token := range []string{"", "wrong-token"} {
			r := httptest.NewRequest("POST", path, nil)
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 401 {
				t.Fatalf("%s: HTTP %d", path, w.Code)
			}
		}
	}
}

func TestUnpairedAgentRejectsMissingToken(t *testing.T) {
	h := NewAPI(filepath.Join(t.TempDir(), "missing"), nil, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/health", nil))
	if w.Code != 401 {
		t.Fatalf("status %d", w.Code)
	}
}
func TestAgentHealthReportsProtocol(t *testing.T) {
	h, _ := testAPI(t)
	r := httptest.NewRequest("GET", "/health", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var v agentproto.Health
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || v.Protocol != 1 || v.AgentVersion != "test" {
		t.Fatalf("%d: %+v", w.Code, v)
	}
}
func TestAgentReloadsTokenHash(t *testing.T) {
	h, file := testAPI(t)
	sum := sha256.Sum256([]byte("replacement"))
	if err := os.WriteFile(file, []byte(hex.EncodeToString(sum[:])), 0600); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"test-token", "replacement"} {
		r := httptest.NewRequest("GET", "/health", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := 401
		if token == "replacement" {
			want = 200
		}
		if w.Code != want {
			t.Fatalf("status %d, want %d", w.Code, want)
		}
	}
}
