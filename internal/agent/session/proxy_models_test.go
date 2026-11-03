package session

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

func TestModelMetadataUsesSiblingAPI(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.URL.Path)) }))
	defer upstream.Close()
	h := &Helper{engines: map[string]*engine{"e": {definition: engines.Definition{APIBase: upstream.URL + "/v1"}, status: Status{State: "ready"}}}}
	for _, test := range []struct{ method, path, want string }{{"GET", "/api/v1/models", "/api/v1/models"}, {"GET", "/models", "/v1/models"}, {"POST", "/api/v1/models", "/v1/api/v1/models"}, {"GET", "/api/v1/other", "/v1/api/v1/other"}} {
		w := httptest.NewRecorder()
		h.Proxy("e").ServeHTTP(w, httptest.NewRequest(test.method, "http://engine"+test.path, nil))
		if w.Code != 200 || w.Body.String() != test.want {
			t.Fatalf("%s %s: %d %s", test.method, test.path, w.Code, w.Body)
		}
	}
}
