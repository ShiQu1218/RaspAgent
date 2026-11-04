package session

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
)

func TestModelMetadataUsesSiblingAPI(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.URL.Path)) }))
	defer upstream.Close()
	h := &Helper{localHTTP: localClient(), engines: map[string]*engine{"e": {definition: engines.Definition{APIBase: upstream.URL + "/v1"}, status: Status{State: "ready"}}}}
	defer h.localHTTP.CloseIdleConnections()
	for _, test := range []struct{ method, path, want string }{{"GET", "/api/v1/models", "/api/v1/models"}, {"GET", "/models", "/v1/models"}, {"POST", "/api/v1/models", "/v1/api/v1/models"}, {"GET", "/api/v1/other", "/v1/api/v1/other"}} {
		w := httptest.NewRecorder()
		h.Proxy("e").ServeHTTP(w, httptest.NewRequest(test.method, "http://engine"+test.path, nil))
		if w.Code != 200 || w.Body.String() != test.want {
			t.Fatalf("%s %s: %d %s", test.method, test.path, w.Code, w.Body)
		}
	}
}

func TestModelProxyReusesAndClosesConnections(t *testing.T) {
	var connections atomic.Int32
	closed := make(chan struct{}, 10)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	upstream.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	upstream.Start()
	defer upstream.Close()
	h := NewHelper(nil)
	defer h.Close()
	done := make(chan struct{})
	close(done)
	h.engines["e"] = &engine{definition: engines.Definition{APIBase: upstream.URL}, status: Status{State: "ready"}, cancel: func() {}, kill: func() error { return nil }, done: done}
	for i := 0; i < 10; i++ {
		w := httptest.NewRecorder()
		h.Proxy("e").ServeHTTP(w, httptest.NewRequest("GET", "http://engine/models", nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if connections.Load() != 1 {
		t.Fatalf("connections=%d", connections.Load())
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("idle connection survived helper close")
	}
}
