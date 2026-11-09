package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
)

func TestMetricsStreamEndsWhenViewerDisconnects(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(handler(s))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost"
	req.Header.Set("Tailscale-User-Login", "owner@example.com")
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("response: %d %v", res.StatusCode, res.Header)
	}
	scanner := bufio.NewScanner(res.Body)
	if !scanner.Scan() || scanner.Text() != "event: metrics" {
		t.Fatal("missing metrics event")
	}
	if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "data: ") {
		t.Fatal("missing metrics data")
	}
	var event struct {
		Stale  bool
		PC, Pi map[string]any
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(scanner.Text(), "data: ")), &event); err != nil {
		t.Fatal(err)
	}
	if !event.Stale || event.Pi == nil || event.PC == nil {
		t.Fatalf("unpaired metrics: %+v", event)
	}
	cancel()
}

func TestTailnetMetricsMonitorPlugin(t *testing.T) {
	s := testStore(t)
	const origin = "https://desk.tailnet.ts.net:8443"
	whois := func(context.Context, string) (string, error) {
		return "owner@example.com", nil
	}

	t.Run("routes 404 when monitor is off", func(t *testing.T) {
		h := New(Deps{
			Store:        s,
			HubURL:       "http://127.0.0.1:8444",
			Origin:       origin,
			Owner:        "owner@example.com",
			IdentityMode: identity.ModeTailnet,
			WhoIs:        whois,
			Monitor:      false,
		})
		for _, path := range []string{"/api/v1/metrics", "/api/v1/metrics/snapshot"} {
			r := httptest.NewRequest(http.MethodGet, origin+path, nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s with monitor off = %d %s, want 404", path, w.Code, w.Body)
			}
		}
	})

	t.Run("snapshot and stream when monitor is on", func(t *testing.T) {
		h := New(Deps{
			Store:        s,
			HubURL:       "http://127.0.0.1:8444",
			Origin:       origin,
			Owner:        "owner@example.com",
			IdentityMode: identity.ModeTailnet,
			WhoIs:        whois,
			Monitor:      true,
		})

		rSnap := httptest.NewRequest(http.MethodGet, origin+"/api/v1/metrics/snapshot", nil)
		wSnap := httptest.NewRecorder()
		h.ServeHTTP(wSnap, rSnap)
		if wSnap.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/metrics/snapshot = %d %s, want 200", wSnap.Code, wSnap.Body)
		}
		var snap map[string]any
		if err := json.Unmarshal(wSnap.Body.Bytes(), &snap); err != nil {
			t.Fatalf("decode snapshot: %v", err)
		}
		if _, ok := snap["cpuPercent"]; !ok {
			t.Fatalf("snapshot missing cpuPercent key: %s", wSnap.Body)
		}

		// Stream in tailnet mode includes pc and omits pi.
		ts := httptest.NewServer(h)
		defer ts.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/metrics", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/metrics = %d, want 200", res.StatusCode)
		}
		scanner := bufio.NewScanner(res.Body)
		if !scanner.Scan() || scanner.Text() != "event: metrics" {
			t.Fatal("missing metrics event")
		}
		if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "data: ") {
			t.Fatal("missing metrics data")
		}
		var rawEvent map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(scanner.Text(), "data: ")), &rawEvent); err != nil {
			t.Fatal(err)
		}
		if _, hasPi := rawEvent["pi"]; hasPi {
			t.Fatalf("tailnet metrics event should omit pi: %v", rawEvent)
		}
		if rawEvent["pc"] == nil {
			t.Fatalf("tailnet metrics event missing pc: %v", rawEvent)
		}
	})
}

