package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/mcpserver"
)

func TestBrowseRoutesAreHumanOwnerOnly(t *testing.T) {
	h := handler(testStore(t))
	if w := setupRequest(h, "owner@example.com", "GET", "/api/v1/browse", ""); w.Code != 403 {
		t.Fatalf("unregistered owner: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/setup", `{"step":"owner","completed":false}`); w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct{ method, path string }{{"GET", "/api/v1/browse"}, {"POST", "/api/v1/browse/folder?path=D%3A%5C&name=New"}} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("Authorization", "Bearer external-ai")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("AI: %d %s", w.Code, w.Body)
		}
		w = setupRequest(h, "other@example.com", tc.method, tc.path, "")
		if w.Code != 403 {
			t.Fatalf("non-owner: %d %s", w.Code, w.Body)
		}
		w = setupRequest(h, "owner@example.com", tc.method, tc.path, "")
		if w.Code != 503 {
			t.Fatalf("owner route: %d %s", w.Code, w.Body)
		}
	}
	for name := range mcpserver.ToolClasses() {
		if strings.Contains(name, "browse") {
			t.Fatalf("MCP exposes %s", name)
		}
	}
}
