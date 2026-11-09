package chat_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/server"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type proxyHost struct {
	enginehost.Host
	handler http.Handler
}

func (h proxyHost) Proxy(string) http.Handler { return h.handler }
func (h proxyHost) Status(context.Context, string) (enginehost.Status, error) {
	return enginehost.Status{State: "ready"}, nil
}

func setup(t *testing.T, host enginehost.Host, kind string) (http.Handler, *store.Store) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	d := engines.Definition{ID: "test", Name: "Test", Host: "pc", ComputerID: 1, Type: kind, Start: "test-cli", APIBase: "http://127.0.0.1:1234/v1", HealthURL: "http://127.0.0.1:1234/v1/models"}
	if err := (engines.Repository{DB: s.DB}).Save(context.Background(), d, true); err != nil {
		t.Fatal(err)
	}
	return server.New(server.Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pc": host}}), s
}

func request(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, "https://hub.example"+path, strings.NewReader(body))
	r.Host = "localhost"
	r.Header.Set("Tailscale-User-Login", "owner@example.com")
	r.Header.Set("Origin", "https://hub.example")
	r.Header.Set("Content-Type", "application/json")
	return r
}

func chatBody(prompt, conversation string) string {
	b, _ := json.Marshal(map[string]any{"engineId": "test", "model": "test-model", "messages": []map[string]string{{"role": "user", "content": prompt}}})
	return string(b)
}

func serve(h http.Handler, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request("POST", "/api/v1/chat", body))
	return w
}

func openAIHost(t *testing.T, handler http.HandlerFunc) enginehost.Host {
	t.Helper()
	up := httptest.NewServer(handler)
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)
	return proxyHost{handler: httputil.NewSingleHostReverseProxy(u)}
}

func TestOpenAIStreamRelaysDeltas(t *testing.T) {
	release := make(chan struct{})
	host := openAIHost(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		var input struct {
			Stream   bool
			Model    string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || !input.Stream || input.Model != "test-model" || len(input.Messages) != 1 || input.Messages[0].Content != "hello" {
			t.Errorf("request = %+v, %v", input, err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"first\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"second\"}}]}\n\ndata: [DONE]\n\n")
	})
	h, _ := setup(t, host, "openai-api")
	ts := httptest.NewServer(h)
	defer ts.Close()
	r := request("POST", "/api/v1/chat", chatBody("hello", ""))
	r.URL, _ = url.Parse(ts.URL + "/api/v1/chat")
	r.RequestURI = ""
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Do(r)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	var first strings.Builder
	for scanner.Scan() {
		first.WriteString(scanner.Text())
		if scanner.Text() == "" && strings.Contains(first.String(), "event: delta") {
			break
		}
	}
	close(release)
	rest, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || !strings.HasPrefix(first.String(), "event: work") || !strings.Contains(first.String(), "event: delta") || !strings.Contains(first.String(), "first") || !strings.Contains(string(rest), "second") || !strings.Contains(string(rest), "event: done") {
		t.Fatalf("stream = %d %q %q, %v", res.StatusCode, first.String(), rest, err)
	}
}

func TestModelListProxied(t *testing.T) {
	h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Method != "GET" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"data":[{"id":"alpha"},{"id":"beta"}]}`)
	}), "openai-api")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request("GET", "/api/v1/engines/test/models", ""))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `["alpha","beta"]` {
		t.Fatalf("models = %d %s", w.Code, w.Body.String())
	}
}

func TestClientDisconnectCancelsUpstream(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(canceled)
	}), "openai-api")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), request("POST", "/api/v1/chat", chatBody("hello", "")).WithContext(ctx))
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not start")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream was not canceled")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("chat did not return")
	}
}

func TestUpstreamErrorBecomesErrorEvent(t *testing.T) {
	for _, status := range []int{503, 200} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) {
				if status != 200 {
					w.WriteHeader(status)
					fmt.Fprint(w, "model unavailable")
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"error\":{\"message\":\"model unavailable\"}}\n\n")
			}), "openai-api")
			w := serve(h, chatBody("hello", ""))
			if !strings.Contains(w.Body.String(), "event: error") || !strings.Contains(w.Body.String(), "model unavailable") || strings.Contains(w.Body.String(), "event: done") {
				t.Fatalf("response = %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestHubStoresChatContentOnlyInHistory(t *testing.T) {
	for _, kind := range []string{"openai-api"} {
		t.Run(kind, func(t *testing.T) {
			secret := "private-prompt-7c95"
			var host enginehost.Host

			host = openAIHost(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\ndata: [DONE]\n\n", secret)
			})
			h, s := setup(t, host, kind)
			w := serve(h, chatBody(secret, ""))
			if !strings.Contains(w.Body.String(), "event: done") {
				t.Fatalf("chat failed: %s", w.Body.String())
			}
			rows, err := s.DB.Query("SELECT name FROM sqlite_master WHERE type='table'")
			if err != nil {
				t.Fatal(err)
			}
			var tables []string
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err != nil {
					t.Fatal(err)
				}
				tables = append(tables, name)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			for _, table := range tables {
				if table == "work_records" || table == "work_events" {
					continue
				}
				r, err := s.DB.Query(`SELECT * FROM "` + strings.ReplaceAll(table, `"`, `""`) + `"`)
				if err != nil {
					t.Fatal(err)
				}
				cols, err := r.Columns()
				if err != nil {
					t.Fatal(err)
				}
				for r.Next() {
					vals := make([]any, len(cols))
					ptrs := make([]any, len(cols))
					for i := range vals {
						ptrs[i] = &vals[i]
					}
					if err := r.Scan(ptrs...); err != nil {
						t.Fatal(err)
					}
					for _, v := range vals {
						if strings.Contains(fmt.Sprint(v), secret) {
							t.Errorf("chat content in %s", table)
						}
					}
				}
				if err := r.Err(); err != nil {
					t.Fatal(err)
				}
				r.Close()
			}
			var count int
			if err := s.DB.QueryRow("SELECT count(*) FROM audit_log WHERE operation='chat' AND result='success'").Scan(&count); err != nil || count != 1 {
				t.Fatalf("audit count=%d err=%v", count, err)
			}
		})
	}
}

// A real agent run easily passes 1 MiB, the limit that applies to commands.
func TestOpenAIOmitsUnspecifiedModel(t *testing.T) {
	h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if _, exists := body["model"]; exists {
			t.Error("unspecified model must be omitted")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}), "openai-api")
	w := serve(h, `{"engineId":"test","messages":[{"role":"user","content":"hello"}]}`)
	if !strings.Contains(w.Body.String(), "event: done") {
		t.Fatalf("response=%s", w.Body.String())
	}
}

func TestChatRejectsInvalidInput(t *testing.T) {
	h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid chat reached model") }), "openai-api")
	for _, body := range []string{
		`{"engineId":"test","messages":[]}`,
		`{"engineId":"test","messages":[{"role":"tool","content":"hello"}]}`,
		chatBody("hello", "") + `{}`,
		`{"engineId":"test","messages":[{"role":"user","content":"hello"}],"unknown":true}`,
		chatBody(strings.Repeat("x", 256<<10), ""),
	} {
		if w := serve(h, body); w.Code != 400 {
			t.Errorf("invalid request returned %d", w.Code)
		}
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestChatOnlyDisablesWriteDeadlineOnStreams(t *testing.T) {
	for _, route := range []struct {
		method, path string
		disabled     bool
	}{
		{"POST", "/engine-host/agents/test/prompt", true},
		{"POST", "/engine-host/proxy/test/chat/completions", true},
		{"GET", "/engine-host/proxy/test/models", false},
		{"POST", "/engine-host/command", false},
		{"GET", "/engine-host/agents/test/events", true},
	} {
		w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
		if !session.ChatWriteDeadline(w, httptest.NewRequest(route.method, "http://agent"+route.path, nil)) {
			t.Fatal("deadline change failed")
		}
		if (len(w.deadlines) == 1) != route.disabled || len(w.deadlines) > 0 && !w.deadlines[0].IsZero() {
			t.Errorf("%s %s deadlines=%v", route.method, route.path, w.deadlines)
		}
	}
}

func TestOpenAIRejectsBrokenStreams(t *testing.T) {
	for _, body := range []string{"data: invalid\n\n", "data: {\"choices\":[]}\n\n", "data: " + strings.Repeat("x", (1<<20)+1) + "\n\n"} {
		h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }), "openai-api")
		w := serve(h, chatBody("hello", ""))
		if !strings.Contains(w.Body.String(), "event: error") || strings.Contains(w.Body.String(), "event: done") {
			t.Fatalf("broken stream accepted: %s", w.Body.String())
		}
	}
}

func TestModelListRejectsInvalidUpstream(t *testing.T) {
	for _, body := range []string{`invalid`, `{}`, `{"data":[{"id":""}]}`, `{"data":[]} {}`} {
		h, _ := setup(t, openAIHost(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }), "openai-api")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request("GET", "/api/v1/engines/test/models", ""))
		if w.Code != 502 {
			t.Errorf("invalid model list returned %d: %s", w.Code, body)
		}
	}
}
