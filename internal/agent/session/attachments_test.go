package session

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
)

func TestAttachmentIOProcess(t *testing.T) {
	if os.Getenv("RASPAGENT_ATTACHMENT_TEST") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "attachment-test" {
			if err := AttachmentIO(os.Args[i+1:], os.Stdin, os.Stdout); err != nil {
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(1)
}

func TestAttachmentsUseExecutionAccountCommand(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	dir := t.TempDir()
	if _, err := h.StartAgent(context.Background(), AgentCommand{ID: "files", Command: managedCommand(), WorkingDir: dir, AttachmentFolder: "attachments"}); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	h.AttachmentCommand = func(ctx context.Context, args ...string) *exec.Cmd {
		actions = append(actions, args[0])
		cmd := exec.CommandContext(ctx, binary, append([]string{"-test.run=^TestAttachmentIOProcess$", "attachment-test"}, args...)...)
		cmd.Env = append(os.Environ(), "RASPAGENT_ATTACHMENT_TEST=1")
		return cmd
	}
	var attachment api.Attachment
	for i, want := range []int{201, 409} {
		w := httptest.NewRecorder()
		h.AgentHandler().ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/files/attachments?name=image.gif", strings.NewReader("GIF89a")))
		if w.Code != want {
			t.Fatalf("upload %d: %d %s", i, w.Code, w.Body)
		}
		if i == 0 {
			if err := json.Unmarshal(w.Body.Bytes(), &attachment); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, images, err := h.agentPrompt("files", api.SessionPrompt{Attachments: &[]api.Attachment{attachment}}, true)
	if err != nil || len(images) != 1 || images[0].Data != "R0lGODlh" {
		t.Fatalf("images=%v err=%v", images, err)
	}
	if strings.Join(actions, ",") != "upload,upload,image" {
		t.Fatal(actions)
	}
	for _, args := range [][]string{{"upload", dir, "../escape", "bad.txt"}, {"upload", dir, "", "../bad"}} {
		var reply strings.Builder
		if err := AttachmentIO(args, strings.NewReader("data"), &reply); err != nil {
			t.Fatal(err)
		}
		var result attachmentReply
		if err := json.Unmarshal([]byte(reply.String()), &result); err != nil || result.Error == "" {
			t.Fatalf("unsafe path accepted: %v %v", args, err)
		}
	}
}

func TestSlowAttachmentClearsServiceAndHelperDeadlines(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	if _, err := h.StartAgent(context.Background(), AgentCommand{ID: "files", Command: managedCommand(), WorkingDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	helper := httptest.NewUnstartedServer(Handler(h))
	helper.Config.ReadTimeout, helper.Config.WriteTimeout = 50*time.Millisecond, 100*time.Millisecond
	helper.Start()
	defer helper.Close()
	u, _ := url.Parse(helper.URL)
	proxy := httputil.NewSingleHostReverseProxy(u)
	service := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ChatWriteDeadline(w, r) {
			proxy.ServeHTTP(w, r)
		}
	}))
	service.Config.ReadTimeout, service.Config.WriteTimeout = 50*time.Millisecond, 100*time.Millisecond
	service.Start()
	defer service.Close()
	reader, writer := io.Pipe()
	go func() {
		defer writer.Close()
		writer.Write([]byte("a"))
		time.Sleep(200 * time.Millisecond)
		writer.Write([]byte("b"))
	}()
	defer reader.Close()
	res, err := http.Post(service.URL+"/engine-host/agents/files/attachments?name=slow.txt", "application/octet-stream", reader)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 201 {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("slow upload: %d %s", res.StatusCode, body)
	}
}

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
