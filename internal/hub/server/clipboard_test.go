package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/mcpserver"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func TestClipboardRoutesAreHumanOnly(t *testing.T) {
	h := handler(testStore(t))
	for _, method := range []string{"GET", "PUT"} {
		r := httptest.NewRequest(method, "/api/v1/clipboard", strings.NewReader(`{"text":"secret"}`))
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		w = setupRequest(h, "owner@example.com", method, "/api/v1/clipboard", `{"text":"secret"}`)
		if w.Code == 404 {
			t.Fatal("clipboard route missing")
		}
	}
	for name := range mcpserver.ToolClasses() {
		if strings.Contains(name, "clipboard") {
			t.Fatalf("MCP exposes %s", name)
		}
	}
}
func TestClipboardAuditHasNoContent(t *testing.T) {
	s := testStore(t)
	mux := httpClipboardTest(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			w.WriteHeader(204)
		} else {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"text":"private 中文😀"}`))
		}
	})
	for _, method := range []string{"PUT", "GET"} {
		w := setupRequest(mux, "owner@example.com", method, "/api/v1/clipboard", `{"text":"private 中文😀"}`)
		if w.Code != 200 && w.Code != 204 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	rows, err := s.DB.Query(`SELECT operation,params,result FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var op, p, r string
		if err := rows.Scan(&op, &p, &r); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(p+r, "private") || strings.Contains(p+r, "中文") {
			t.Fatal("clipboard content in audit")
		}
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("audit rows=%d", n)
	}
}
func TestClipboardNeedsSession(t *testing.T) {
	s := testStore(t)
	h := httpClipboardTest(t, s, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		w.Write([]byte(`{"error":{"code":"no_user_session","message":"No helper"}}`))
	})
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/clipboard", "")
	if w.Code != 503 || !strings.Contains(w.Body.String(), "no_user_session") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
func httpClipboardTest(t *testing.T, s *store.Store, upstream http.HandlerFunc) http.Handler {
	t.Helper()
	a := httptest.NewServer(upstream)
	t.Cleanup(a.Close)
	mux := http.NewServeMux()
	registerClipboard(mux, func(context.Context) (string, string, error) { return a.URL, "token", nil }, ops.NewRunner(s, ops.HumanDecider{}))
	return identity.Middleware("owner@example.com", "https://hub.example", identity.ModeServeSocket)(mux)
}

func TestClipboardRejectsInvalidText(t *testing.T) {
	s := testStore(t)
	h := httpClipboardTest(t, s, func(http.ResponseWriter, *http.Request) { t.Fatal("invalid text reached Agent") })
	for _, body := range []string{`{}`, `{"text":"a\u0000b"}`, `{"text":"a"} {}`, `{"text":"` + strings.Repeat("a", (1<<20)+1) + `"}`} {
		w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/clipboard", body)
		if w.Code != 400 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}
