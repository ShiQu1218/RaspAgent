package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/winfiles"
	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fileTransport struct {
	handler http.Handler
	t       *testing.T
}

func (tr fileTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "100.64.0.1:8765" || r.Header.Get("Authorization") != "Bearer paired-test-token" {
		tr.t.Errorf("invalid Agent request: %s", r.URL)
	}
	w := httptest.NewRecorder()
	tr.handler.ServeHTTP(w, r)
	return w.Result(), nil
}
func TestMCPFileOperationsEnforceSharesAndAudit(t *testing.T) {
	session, p, _, id, s := mcpFixture(t, nil)
	root := t.TempDir()
	agent := winfiles.NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	raw, err := json.Marshal([]api.Share{{Name: "docs", Path: root}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	agent.ServeHTTP(w, httptest.NewRequest("PUT", "/shares", bytes.NewReader(raw)))
	if w.Code != 200 {
		t.Fatalf("share setup: %d %s", w.Code, w.Body)
	}
	previous := mcpFileHTTP
	mcpFileHTTP = &http.Client{Transport: fileTransport{agent, t}}
	t.Cleanup(func() { mcpFileHTTP = previous })
	if _, err := s.DB.Exec("INSERT INTO agent_pairing(id,mac,agent_url) VALUES(1,'test-mac','http://100.64.0.1:8765')"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.AgentTokenPath(), []byte(`{"token":"paired-test-token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	policy := ops.DefaultPolicy()
	policy[ops.HighRisk] = ops.Allow
	if err := p.SetPolicy(context.Background(), id, policy); err != nil {
		t.Fatal(err)
	}
	content := base64.StdEncoding.EncodeToString([]byte("private file bytes"))
	callFile := func(name, path string, wantError bool) {
		t.Helper()
		args := map[string]any{"share": "docs", "path": path}
		if name == "files_upload" || name == "files_overwrite" {
			args["content"] = content
		}
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != wantError {
			t.Fatalf("%s: %+v err=%v", name, result, err)
		}
	}
	callFile("files_upload", "test.txt", false)
	data, err := os.ReadFile(filepath.Join(root, "test.txt"))
	if err != nil || string(data) != "private file bytes" {
		t.Fatalf("data=%q err=%v", data, err)
	}
	callFile("files_upload", "test.txt", true)
	callFile("files_read", "test.txt", false)
	callFile("files_overwrite", "test.txt", false)
	callFile("files_read", "../outside", true)
	callFile("files_list", "", false)
	callFile("files_delete", "test.txt", false)
	if _, err := os.Stat(filepath.Join(root, "test.txt")); !os.IsNotExist(err) {
		t.Fatalf("delete err=%v", err)
	}
	rows, err := s.DB.Query("SELECT params FROM audit_log")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, content) || strings.Contains(raw, "private file bytes") {
			t.Fatal("file contents persisted")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
func TestMCPFileClientRejectsRedirects(t *testing.T) {
	response, err := mcpFileHTTP.CheckRedirect(nil, nil), http.ErrUseLastResponse
	if response != err {
		t.Fatal(response)
	}
	transport, ok := mcpFileHTTP.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Fatal("file credentials could reach an environment proxy")
	}
}
