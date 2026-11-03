package files

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func TestBrowseHumanOnlyAndAudit(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	calls := 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer paired" {
			t.Error("missing paired token")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"path":"D:\\Work","parent":"D:\\","folders":[]}`))
	}))
	defer agent.Close()
	h := New(func(context.Context) (string, string, error) { return agent.URL, "paired", nil }, ops.NewRunner(s, ops.HumanDecider{}), s.DB)
	for _, tc := range []struct{ method, path string }{{"GET", "/api/v1/browse"}, {"POST", "/api/v1/browse/folder?path=D%3A%5CWork&name=Reports"}} {
		before := calls
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != 403 || calls != before {
			t.Fatalf("non-human %s: %d %s, calls=%d", tc.path, w.Code, w.Body, calls)
		}
		w = httptest.NewRecorder()
		authenticated(h).ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != 200 || calls != before+1 {
			t.Fatalf("human %s: %d %s", tc.path, w.Code, w.Body)
		}
	}
	var class, params string
	if err := s.DB.QueryRow("SELECT class,params FROM audit_log WHERE operation='browse_create_folder' ORDER BY id DESC LIMIT 1").Scan(&class, &params); err != nil {
		t.Fatal(err)
	}
	if class != "permission-admin" || !strings.Contains(params, "Reports") || !strings.Contains(params, "Work") {
		t.Fatalf("audit: %s %s", class, params)
	}
}
