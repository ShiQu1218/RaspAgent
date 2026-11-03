package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPairingExchangeValidatesResponse(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{{"valid", 200, `{"token":"` + token + `"}`, true}, {"bad code", 401, `{}`, false}, {"redirect", 302, `{}`, false}, {"invalid JSON", 200, `{`, false}, {"missing token", 200, `{}`, false}, {"short token", 200, `{"token":"eA"}`, false}, {"bad encoding", 200, `{"token":"!"}`, false}, {"trailing JSON", 200, `{"token":"` + token + `"} {}`, false}} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/v1/pairing/complete" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["code"] != "test-code" {
					t.Errorf("payload: %v", err)
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			hash, err := exchangeToken(context.Background(), s.Client(), s.URL, []byte(`{"code":"test-code"}`))
			if (err == nil) != tc.ok {
				t.Fatalf("error %v", err)
			}
			if tc.ok {
				sum := sha256.Sum256([]byte(token))
				if string(hash) != hex.EncodeToString(sum[:]) {
					t.Fatal("wrong hash")
				}
			}
		})
	}
}

func TestPairRejectsInvalidInputBeforeLocalChanges(t *testing.T) {
	for _, url := range []string{"http://hub.example.ts.net", "https://example.test", "https://hub.example.ts.net/path", "https://user@hub.example.ts.net", "https://hub.example.ts.net?", "https://hub.example.ts.net/#", "https://hub.example.ts.net:443", "https://127.0.0.1", "%"} {
		if err := Pair(context.Background(), url, "test-code", "test"); err == nil {
			t.Errorf("accepted %s", url)
		}
	}
	for _, code := range []string{"", strings.Repeat("x", 257)} {
		if err := Pair(context.Background(), "https://hub.example.ts.net", code, "test"); err == nil {
			t.Fatal("invalid code accepted")
		}
	}
}
func TestServiceStopsBeforeDiscoveryWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := serve(ctx, "test", "missing"); err != nil {
		t.Fatal(err)
	}
}
