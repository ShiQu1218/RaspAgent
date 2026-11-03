package session

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
)

func TestAgentAttachmentsStayInsideWorkingFolder(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	dir := t.TempDir()
	_, err := h.StartAgent(context.Background(), AgentCommand{ID: "files", Command: managedCommand(), WorkingDir: dir, AttachmentFolder: "attachments"})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.AgentHandler()
	for _, name := range []string{"../escape.txt", "CON", "a/b.txt", `a\b.txt`, "/absolute.txt", "trailing. "} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/files/attachments?name="+strings.ReplaceAll(name, " ", "%20"), strings.NewReader("data")))
		if w.Code != 400 {
			t.Fatalf("%q: %d %s", name, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/files/attachments?name=note.txt", strings.NewReader("hello")))
	if w.Code != 201 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	var a api.Attachment
	if err = json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Path != filepath.Join(dir, "attachments", "note.txt") || a.IsImage {
		t.Fatalf("%+v", a)
	}
	data, err := os.ReadFile(a.Path)
	if err != nil || string(data) != "hello" {
		t.Fatalf("%s %v", data, err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/files/attachments?name=note.txt", strings.NewReader("replace")))
	if w.Code != 409 {
		t.Fatalf("overwrite: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/files/prompt", strings.NewReader(`{"text":"read","attachments":[{"path":"outside","name":"note.txt","isImage":false}]}`)))
	if w.Code != 400 {
		t.Fatalf("forged attachment: %d %s", w.Code, w.Body)
	}
}

func TestAgentRejectsEscapingAttachmentFolder(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	if _, err := h.StartAgent(context.Background(), AgentCommand{ID: "bad", Command: managedCommand(), WorkingDir: t.TempDir(), AttachmentFolder: "../outside"}); err == nil {
		t.Fatal("escaping folder accepted")
	}
}
