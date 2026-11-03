package modelproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProxyTokenIsScopedToOneSession(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("session secret forwarded")
		}
		w.WriteHeader(204)
	})
	a, err := New("engine-a", "/v1", upstream)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New("engine-b", "/v1", upstream)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	request := func(p *Proxy, token string) int {
		r := httptest.NewRequest("POST", "/v1/messages", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w.Code
	}
	if got := request(a, a.Token); got != 204 {
		t.Fatal(got)
	}
	if got := request(b, a.Token); got != 401 {
		t.Fatalf("another engine accepted token: %d", got)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if got := request(a, a.Token); got != 401 {
		t.Fatalf("closed session accepted token: %d", got)
	}
}

func TestProxyAllowsOnlyModelPaths(t *testing.T) {
	p, err := New("engine", "/v1", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/") {
			t.Fatal(r.URL.Path)
		}
		w.WriteHeader(204)
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, path := range []string{"/v1/messages", "/v1/models", "/v1/chat/completions", "/health", "/engine-host/start", "/v1/../admin", "/v1/%2e%2e/admin", "/v1//messages", "/v1/models?url=http://evil"} {
		req, err := http.NewRequest("POST", p.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("x-api-key", p.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		want := 403
		if path == "/v1/messages" || path == "/v1/models" || path == "/v1/chat/completions" {
			want = 204
		}
		if res.StatusCode != want {
			t.Errorf("%s: %d want %d", path, res.StatusCode, want)
		}
	}
}
