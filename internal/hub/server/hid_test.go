package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/hid"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

type stubHIDPort struct {
	buf    bytes.Buffer
	writes atomic.Int32
}

func (p *stubHIDPort) Flush() error { return nil }
func (p *stubHIDPort) Close() error { return nil }
func (p *stubHIDPort) Write(b []byte) (int, error) {
	p.writes.Add(1)
	if len(b) >= 6 {
		cmd := b[3]
		var data []byte
		if cmd == 0x01 {
			data = []byte{0x31, 0x01, 0x00, 0, 0, 0, 0, 0}
		} else {
			data = []byte{0x00}
		}
		reply := []byte{0x57, 0xAB, 0x00, cmd | 0x80, byte(len(data))}
		reply = append(reply, data...)
		var sum byte
		for _, v := range reply {
			sum += v
		}
		reply = append(reply, sum)
		p.buf.Write(reply)
	}
	return len(b), nil
}
func (p *stubHIDPort) Read(b []byte) (int, error) {
	if p.buf.Len() == 0 {
		return 0, io.EOF
	}
	return p.buf.Read(b)
}

func TestHIDBoundaryAndPrivacy(t *testing.T) {
	s := testStore(t)
	port := &stubHIDPort{}
	var lookups atomic.Int32
	svc := hid.New(hid.Options{
		Lookup: func() ([]hid.Device, error) {
			lookups.Add(1)
			return []hid.Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil
		},
		Open:  func(string) (hid.Port, error) { return port, nil },
		Sleep: func(time.Duration) {},
	})
	defer svc.Close()

	h := New(Deps{Store: s, HID: svc, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})

	// Default disabled: status returns disabled, action returns 403, hardware never probed.
	if w := setupRequest(h, "owner@example.com", "GET", "/api/v1/settings/hid", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("settings default: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "GET", "/api/v1/hid/status", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"disabled"`) {
		t.Fatalf("status disabled: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/hid/key", `{"key":"Enter"}`); w.Code != 403 {
		t.Fatalf("disabled key: %d %s", w.Code, w.Body)
	}
	if lookups.Load() != 0 {
		t.Fatalf("disabled service probed hardware %d times", lookups.Load())
	}

	// Bearer tokens rejected on REST.
	for _, path := range []string{"/settings/hid", "/hid/status", "/hid/key", "/hid/text", "/hid/mouse", "/hid/release"} {
		r := httptest.NewRequest("GET", "https://hub.example/api/v1"+path, nil)
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("bearer on %s: got %d", path, w.Code)
		}
	}

	// Enable HID (allowMcp still false).
	if w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/settings/hid", `{"enabled":true,"allowMcp":false}`); w.Code != 200 {
		t.Fatalf("enable hid: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "GET", "/api/v1/hid/status", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"ready"`) {
		t.Fatalf("status ready: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/hid/mouse", `{"action":"click","button":"left","x":0.5,"y":0.5}`); w.Code != 204 {
		t.Fatalf("mouse click: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/hid/key", `{"steps":[{"key":"Delete","modifiers":["ctrl","alt"]}]}`); w.Code != 204 {
		t.Fatalf("key combo: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/hid/text", `{"text":"MySecretWinPass123"}`); w.Code != 204 {
		t.Fatalf("text: %d %s", w.Code, w.Body)
	}
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/hid/release", ``); w.Code != 204 {
		t.Fatalf("release: %d %s", w.Code, w.Body)
	}

	// Verify typed password never appears in audit_log.
	rows, err := s.DB.Query("SELECT operation, params FROM audit_log WHERE operation='hid_text'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var op, params string
		if err := rows.Scan(&op, &params); err != nil {
			t.Fatal(err)
		}
		found = true
		if strings.Contains(params, "MySecretWinPass123") || strings.Contains(params, `"text"`) {
			t.Fatalf("hid_text audit leaked plaintext: %s", params)
		}
		if !strings.Contains(params, `"length":18`) {
			t.Fatalf("expected length metadata, got %s", params)
		}
	}
	if !found {
		t.Fatal("missing hid_text audit row")
	}

	// Malformed JSON returns fixed 400.
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/hid/text", `{bad`); w.Code != 400 || strings.Contains(w.Body.String(), "bad") {
		t.Fatalf("malformed json leaked or wrong code: %d %s", w.Code, w.Body)
	}
}

func TestHIDMCPGating(t *testing.T) {
	s := testStore(t)
	port := &stubHIDPort{}
	svc := hid.New(hid.Options{
		Lookup: func() ([]hid.Device, error) { return []hid.Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open:   func(string) (hid.Port, error) { return port, nil },
		Sleep:  func(time.Duration) {},
	})
	defer svc.Close()

	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	client, token, err := policy.CreateClient(context.Background(), "ai-tester")
	if err != nil {
		t.Fatal(err)
	}
	p := ops.DefaultPolicy()
	p[ops.HighRisk] = ops.Allow
	if err := policy.SetPolicy(context.Background(), client.ID, p); err != nil {
		t.Fatal(err)
	}

	h := New(Deps{Store: s, HID: svc, Policy: policy, Approvals: approvals, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})

	callMCP := func(tool string, args map[string]any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": tool, "arguments": args},
		})
		r := httptest.NewRequest("POST", "https://hub.example/mcp", bytes.NewReader(body))
		r.Host = "localhost"
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// Enabled=true, AllowMcp=false under Approve policy must refuse immediately without creating an approval card (I4).
	approvePolicy := ops.DefaultPolicy()
	approvePolicy[ops.Control] = ops.Approve
	if err := policy.SetPolicy(context.Background(), client.ID, approvePolicy); err != nil {
		t.Fatal(err)
	}
	if w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/settings/hid", `{"enabled":true,"allowMcp":false}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := callMCP("hid_key", map[string]any{"steps": []map[string]any{{"key": "Enter"}}}); !strings.Contains(w.Body.String(), "hid_mcp_disabled") {
		t.Fatalf("expected immediate hid_mcp_disabled before approval wait, got: %d %s", w.Code, w.Body)
	}
	pending, err := approvals.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected 0 pending approvals when allowMcp=false, got %d", len(pending))
	}

	// Restore Allow policy and enable AllowMcp=true -> succeeds.
	if err := policy.SetPolicy(context.Background(), client.ID, p); err != nil {
		t.Fatal(err)
	}

	// Enable AllowMcp=true -> succeeds.
	if w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/settings/hid", `{"enabled":true,"allowMcp":true}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := callMCP("hid_key", map[string]any{"steps": []map[string]any{{"key": "F2"}}}); w.Code != 200 || strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatalf("expected hid_key success, got: %d %s", w.Code, w.Body)
	}
	if w := callMCP("hid_mouse", map[string]any{"action": "click", "button": "left", "x": 0.25, "y": 0.75}); w.Code != 200 || strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatalf("expected hid_mouse success, got: %d %s", w.Code, w.Body)
	}
}
