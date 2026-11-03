package files

import (
	"context"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadSettingsMustBeInsideShares(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.DB.Exec(`INSERT INTO file_shares(id,settings) VALUES(1,'[{"name":"docs","path":"C:\\Shared"}]')`); err != nil {
		t.Fatal(err)
	}
	h := authenticated(New(func(context.Context) (string, string, error) {
		t.Fatal("settings should not call Agent")
		return "", "", nil
	}, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	for _, body := range []string{`{"defaultLocation":{"share":"missing","folder":""}}`, `{"cameraLocation":{"share":"docs","folder":"../escape"}}`, `{"defaultLocation":{"share":"docs","folder":"C:\\escape"}}`} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader(`{"defaultLocation":{"share":"docs","folder":"photos"},"cameraDatedSubfolder":true}`)))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
func TestUploadSettingsRemovedShareIsReported(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.DB.Exec(`INSERT INTO file_shares(id,settings) VALUES(1,'[{"name":"docs","path":"C:\\Shared"}]')`)
	h := authenticated(New(nil, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader(`{"defaultLocation":{"share":"docs","folder":"photos"}}`)))
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	s.DB.Exec(`UPDATE file_shares SET settings='[]'`)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/settings/uploads", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"invalid":true`) || !strings.Contains(w.Body.String(), `"share":"docs"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestUploadSettingsRejectsNullAndCanSaveReadResponse(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.DB.Exec(`INSERT INTO file_shares(id,settings) VALUES(1,'[{"name":"docs","path":"C:\\Shared"}]')`); err != nil {
		t.Fatal(err)
	}
	h := authenticated(New(nil, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader("null")))
	if w.Code != 400 {
		t.Fatalf("null: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader(`{"defaultLocation":{"share":"docs","folder":"photos"}}`)))
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("resave: %d %s", w.Code, w.Body)
	}
}

func TestUploadSettingsUsesPermissionAdmin(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := authenticated(New(nil, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/settings/uploads", strings.NewReader(`{}`)))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var class string
	if err := s.DB.QueryRow(`SELECT class FROM audit_log WHERE operation='upload_settings_write'`).Scan(&class); err != nil {
		t.Fatal(err)
	}
	if class != "permission-admin" {
		t.Fatalf("class=%s", class)
	}
}
