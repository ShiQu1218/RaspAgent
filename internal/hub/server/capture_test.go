package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/capture"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCaptureBoundary(t *testing.T) {
	s := testStore(t)
	var lookups atomic.Int32
	service := capture.New(capture.Options{Lookup: func() (capture.Device, error) { lookups.Add(1); return capture.Device{}, errors.New("missing") }})
	defer service.Close()
	h := New(Deps{Store: s, Capture: service, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
	if w := setupRequest(h, "owner@example.com", "GET", "/api/v1/settings/capture", ""); !strings.Contains(w.Body.String(), `"computerId":1`) {
		t.Fatalf("default computer missing: %s", w.Body)
	}
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{{"GET", "/api/v1/settings/capture", "", 200}, {"GET", "/api/v1/capture/frame", "", 403}, {"GET", "/api/v1/capture/status", "", 200}, {"PUT", "/api/v1/settings/capture", `{"enabled":true}`, 200}, {"GET", "/api/v1/capture/frame", "", 503}, {"PUT", "/api/v1/settings/capture", `{"enabled":false}`, 200}, {"GET", "/api/v1/capture/frame", "", 403}} {
		w := setupRequest(h, "owner@example.com", tc.method, tc.path, tc.body)
		if w.Code != tc.code {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
	}
	if lookups.Load() != 1 {
		t.Fatalf("disabled looked up device: %d", lookups.Load())
	}
	for _, path := range []string{"/settings/capture", "/capture/status", "/capture/frame"} {
		r := httptest.NewRequest("GET", "https://hub.example/api/v1"+path, nil)
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	for _, body := range []string{`{}`, `null`, `{"enabled":true,"computerId":0}`, `{"enabled":true,"unexpected":1}`, `{"enabled":true} {}`} {
		if w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/settings/capture", body); w.Code != 400 {
			t.Fatalf("accepted %s: %d", body, w.Code)
		}
	}

	noCapture := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/v1/settings/capture", ""},
		{"PUT", "/api/v1/settings/capture", `{"enabled":true}`},
		{"GET", "/api/v1/capture/status", ""},
		{"GET", "/api/v1/capture/frame", ""},
	} {
		w := setupRequest(noCapture, "owner@example.com", tc.method, tc.path, tc.body)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"not_found"`) {
			t.Fatalf("nil capture %s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}
func captureImage(t *testing.T, noSignal bool) []byte {
	t.Helper()
	var im image.Image = image.NewGray(image.Rect(0, 0, 192, 108))
	if noSignal {
		data, err := os.ReadFile("../capture/testdata/nosignal-gc553.png")
		if err != nil {
			t.Fatal(err)
		}
		im, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, im, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func fakeCapture(t *testing.T, data []byte) *capture.Service {
	t.Helper()
	s := capture.New(capture.Options{Lookup: func() (capture.Device, error) { return capture.Device{Path: "synthetic", USBID: "07ca:0553"}, nil }, Start: func(string) (capture.Process, error) {
		r, w := io.Pipe()
		go func() { _, _ = w.Write(data) }()
		return capture.Process{Reader: r, Stop: func() { _ = w.Close() }, Wait: func() error { return nil }}, nil
	}})
	t.Cleanup(s.Close)
	return s
}
func TestCaptureOfflineComputerAuditAndPersistence(t *testing.T) {
	s := testStore(t)
	if _, err := s.DB.Exec("INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')"); err != nil {
		t.Fatal(err)
	}
	service := fakeCapture(t, captureImage(t, true))
	deps := Deps{Store: s, Capture: service, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket}
	h := New(deps)
	w := setupRequest(h, "owner", "PUT", "/api/v1/settings/capture?computer=2", `{"enabled":true}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"computerId":2`) {
		t.Fatalf("default: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner", "GET", "/api/v1/capture/frame", "")
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	for range 3 {
		w = setupRequest(h, "owner", "GET", "/api/v1/capture/frame?computer=2", "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Capture-State") != "no_signal" {
			t.Fatalf("frame: %d %v", w.Code, w.Header())
		}
	}
	var count int
	if err := s.DB.QueryRow("SELECT count(*) FROM audit_log WHERE operation='screen_capture'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit=%d %v", count, err)
	}
	h = New(deps)
	w = setupRequest(h, "owner", "GET", "/api/v1/settings/capture", "")
	if !strings.Contains(w.Body.String(), `"computerId":2`) || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Fatal(w.Body)
	}
}
func TestMCPCaptureImageAndRefusals(t *testing.T) {
	for _, noSignal := range []bool{false, true} {
		t.Run(map[bool]string{false: "signal", true: "no_signal"}[noSignal], func(t *testing.T) {
			s := testStore(t)
			service := fakeCapture(t, captureImage(t, noSignal))
			p := ops.NewPolicyDecider(s, ops.NewApprovals(s))
			client, token, err := p.CreateClient(context.Background(), "capture test")
			if err != nil {
				t.Fatal(err)
			}
			h := New(Deps{Store: s, Capture: service, Policy: p, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "https://hub.example/mcp", HTTPClient: &http.Client{Transport: mcpTransport{token, h}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			call := func() *mcp.CallToolResult {
				t.Helper()
				r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "screen_capture", Arguments: map[string]any{}})
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			if r := call(); !r.IsError || strings.Contains(string(mustJSON(t, r)), "image/jpeg") {
				t.Fatalf("disabled: %+v", r)
			}
			if w := setupRequest(h, "owner", "PUT", "/api/v1/settings/capture", `{"enabled":true}`); w.Code != 200 {
				t.Fatal(w.Body)
			}
			r := call()
			if noSignal {
				if !r.IsError || !strings.Contains(string(mustJSON(t, r)), "no HDMI output") {
					t.Fatalf("no signal: %+v", r)
				}
			} else {
				if r.IsError || len(r.Content) != 1 {
					t.Fatalf("image: %+v", r)
				}
				im, ok := r.Content[0].(*mcp.ImageContent)
				if !ok || im.MIMEType != "image/jpeg" || !bytes.Equal(im.Data, captureImage(t, false)) {
					t.Fatalf("image content: %+v", r.Content)
				}
			}
			policy := ops.DefaultPolicy()
			policy[ops.Control] = ops.Deny
			if err := p.SetPolicy(ctx, client.ID, policy); err != nil {
				t.Fatal(err)
			}
			if !call().IsError {
				t.Fatal("policy bypass")
			}
			var count int
			if err := s.DB.QueryRow("SELECT count(*) FROM audit_log WHERE actor_kind='ai' AND operation='screen_capture'").Scan(&count); err != nil || count != 3 {
				t.Fatalf("audit=%d %v", count, err)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
