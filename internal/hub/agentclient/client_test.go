package agentclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientRequests(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing bearer")
		}
		switch r.URL.Path {
		case "/health":
			if r.Method != "GET" {
				t.Error(r.Method)
			}
			fmt.Fprint(w, `{"agentVersion":"test","protocol":1,"mac":"02:00:00:00:00:01","hasUserSession":false}`)
		case "/shutdown", "/reboot":
			if r.Method != "POST" {
				t.Error(r.Method)
			}
			w.WriteHeader(202)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer s.Close()
	c := New(s.URL, "test-token")
	v, err := c.Health(context.Background())
	if err != nil || v.Protocol != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reboot(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestClientRejectsErrorsAndRedirects(t *testing.T) {
	for _, status := range []int{401, 500, 302} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/other")
				w.WriteHeader(status)
			}))
			defer s.Close()
			c := New(s.URL, "secret")
			if _, err := c.Health(context.Background()); err == nil {
				t.Fatal("error accepted")
			}
			if err := c.Shutdown(context.Background()); err == nil {
				t.Fatal("error accepted")
			}
		})
	}
}
