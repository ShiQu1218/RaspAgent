package agentclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsResponseValidation(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{"CPU":25,"Memory":{"Used":5,"Total":10}}`, true},
		{`{}`, false},
		{`{"CPU":150,"Memory":{"Used":5,"Total":10}}`, false},
		{`{"CPU":25,"Memory":{"Used":11,"Total":10}}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10}} {}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"chrome.exe","Processes":2,"CPUPercent":37,"MemoryBytes":1610612736,"GPUPercent":12}]}`, true},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"chrome.exe","Processes":2,"CPUPercent":37,"MemoryBytes":1610612736}]}`, true},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[` + strings.Repeat(`{"Name":"a.exe","Processes":1,"CPUPercent":1,"MemoryBytes":1},`, 10) + `{"Name":"a.exe","Processes":1,"CPUPercent":1,"MemoryBytes":1}]}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"","Processes":1,"CPUPercent":1,"MemoryBytes":1}]}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"` + strings.Repeat("x", 261) + `","Processes":1,"CPUPercent":1,"MemoryBytes":1}]}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"a.exe","Processes":0,"CPUPercent":1,"MemoryBytes":1}]}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"a.exe","Processes":1,"CPUPercent":-1,"MemoryBytes":1}]}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"a.exe","Processes":1,"CPUPercent":101,"MemoryBytes":1}]}`, false},
		{`{"CPU":25,"Memory":{"Used":5,"Total":10},"Apps":[{"Name":"a.exe","Processes":1,"CPUPercent":1,"MemoryBytes":1,"GPUPercent":101}]}`, false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/metrics" || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("invalid metrics request")
				}
				fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			_, err := New(s.URL, "test-token").Metrics(context.Background())
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t error=%v", tc.valid, err)
			}
		})
	}
}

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
