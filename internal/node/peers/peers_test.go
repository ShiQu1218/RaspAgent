package peers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

const sampleTopology = `{"computers":[],"assistants":[{"id":"a1","name":"Codex"}],"models":[],"grants":[],"layout":{}}`

func TestOnlyOwnerPeers(t *testing.T) {
	s := openTestStore(t)
	var (
		mu      sync.Mutex
		fetched []string
	)
	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "other.tail1.ts.net", OS: "linux", OwnerLogin: "friend@example.com", Online: true},
				{DNSName: "tagged.tail1.ts.net", OS: "linux", OwnerLogin: "", Tagged: true, Online: true},
				{DNSName: "desk.tail1.ts.net", OS: "windows", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(_ context.Context, url string) ([]byte, error) {
			mu.Lock()
			fetched = append(fetched, url)
			mu.Unlock()
			return []byte(sampleTopology), nil
		},
	}

	views, err := c.Views(context.Background())
	if err != nil {
		t.Fatalf("Views: %v", err)
	}
	if len(fetched) != 1 || fetched[0] != "https://desk.tail1.ts.net:8443/api/v1/topology" {
		t.Fatalf("fetched = %v, want [https://desk.tail1.ts.net:8443/api/v1/topology]", fetched)
	}
	if len(views) != 1 || views[0].DNSName != "desk.tail1.ts.net" || views[0].Name != "desk" {
		t.Fatalf("views = %+v", views)
	}

	// Also verify the 64-peer cap.
	var many []tailscale.Peer
	for i := range 70 {
		many = append(many, tailscale.Peer{
			DNSName:    fmt.Sprintf("p%02d.tail1.ts.net", i),
			OS:         "linux",
			OwnerLogin: "owner@example.com",
			Online:     true,
		})
	}
	fetched = nil
	c.List = func(context.Context) ([]tailscale.Peer, error) { return many, nil }
	views, err = c.Views(context.Background())
	if err != nil {
		t.Fatalf("Views with 70 peers: %v", err)
	}
	if len(fetched) != 64 || len(views) != 64 {
		t.Fatalf("fetched=%d views=%d, want 64", len(fetched), len(views))
	}
}

func TestOnlineFetchCaches(t *testing.T) {
	s := openTestStore(t)
	fixedNow := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		Now:   func() time.Time { return fixedNow },
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "desk.tail1.ts.net", OS: "windows", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			return []byte(sampleTopology), nil
		},
	}

	views, err := c.Views(context.Background())
	if err != nil {
		t.Fatalf("Views: %v", err)
	}
	if len(views) != 1 {
		t.Fatalf("len(views) = %d, want 1", len(views))
	}
	v := views[0]
	if v.Name != "desk" || v.DNSName != "desk.tail1.ts.net" || v.URL != "https://desk.tail1.ts.net:8443" || v.OS != "windows" {
		t.Errorf("unexpected view metadata: %+v", v)
	}
	if v.State != "online" {
		t.Errorf("State = %q, want online", v.State)
	}
	if string(v.Topology) != sampleTopology {
		t.Errorf("Topology = %s, want %s", v.Topology, sampleTopology)
	}
	if v.FetchedAt == nil || !v.FetchedAt.Equal(fixedNow) {
		t.Errorf("FetchedAt = %v, want %v", v.FetchedAt, fixedNow)
	}

	var cachedTopo, cachedAt string
	if err := s.DB.QueryRow(`SELECT topology, fetched_at FROM peer_cache WHERE dns_name = ?`, "desk.tail1.ts.net").Scan(&cachedTopo, &cachedAt); err != nil {
		t.Fatalf("query peer_cache: %v", err)
	}
	if cachedTopo != sampleTopology {
		t.Errorf("cached topology = %s, want %s", cachedTopo, sampleTopology)
	}
	if cachedAt == "" {
		t.Error("cached fetched_at is empty")
	}
}

func TestOfflineUsesCache(t *testing.T) {
	s := openTestStore(t)
	t1 := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	now := t1
	online := true

	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		Now:   func() time.Time { return now },
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "desk.tail1.ts.net", OS: "windows", OwnerLogin: "owner@example.com", Online: online},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			if !online {
				t.Error("Fetch should not be called for offline peer")
			}
			return []byte(sampleTopology), nil
		},
	}

	first, err := c.Views(context.Background())
	if err != nil || len(first) != 1 {
		t.Fatalf("first Views: %v, len=%d", err, len(first))
	}

	online = false
	now = t2
	second, err := c.Views(context.Background())
	if err != nil {
		t.Fatalf("second Views: %v", err)
	}
	if len(second) != 1 {
		t.Fatalf("len(second) = %d, want 1", len(second))
	}
	v := second[0]
	if v.State != "offline" {
		t.Errorf("State = %q, want offline", v.State)
	}
	if string(v.Topology) != sampleTopology {
		t.Errorf("Topology = %s, want %s", v.Topology, sampleTopology)
	}
	if v.FetchedAt == nil || !v.FetchedAt.Equal(*first[0].FetchedAt) {
		t.Errorf("FetchedAt = %v, want %v", v.FetchedAt, first[0].FetchedAt)
	}
}

func TestNeverAnsweredIsHidden(t *testing.T) {
	s := openTestStore(t)
	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "phone.tail1.ts.net", OS: "iOS", OwnerLogin: "owner@example.com", Online: true},
				{DNSName: "tablet.tail1.ts.net", OS: "android", OwnerLogin: "owner@example.com", Online: false},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			return nil, errors.New("connection refused")
		},
	}

	views, err := c.Views(context.Background())
	if err != nil {
		t.Fatalf("Views: %v", err)
	}
	if len(views) != 0 {
		t.Fatalf("views = %+v, want empty", views)
	}
}

func TestJunkResponseKeepsCache(t *testing.T) {
	s := openTestStore(t)
	t1 := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	now := t1
	responseBody := sampleTopology

	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		Now:   func() time.Time { return now },
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "desk.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			return []byte(responseBody), nil
		},
	}

	if _, err := c.Views(context.Background()); err != nil {
		t.Fatalf("initial Views: %v", err)
	}

	for _, junk := range []string{
		`<html><body>not a node</body></html>`,
		`{"hello":"world"}`,
		`{"assistants":"not-an-array"}`,
		`{"assistants":null}`,
		`[]`,
	} {
		now = now.Add(time.Minute)
		responseBody = junk
		views, err := c.Views(context.Background())
		if err != nil {
			t.Fatalf("Views after %q: %v", junk, err)
		}
		if len(views) != 1 {
			t.Fatalf("len(views) after %q = %d, want 1", junk, len(views))
		}
		v := views[0]
		if v.State != "unreachable" {
			t.Errorf("after %q: State = %q, want unreachable", junk, v.State)
		}
		if string(v.Topology) != sampleTopology {
			t.Errorf("after %q: Topology = %s, want %s", junk, v.Topology, sampleTopology)
		}
		if v.FetchedAt == nil || !v.FetchedAt.Equal(t1) {
			t.Errorf("after %q: FetchedAt = %v, want %v", junk, v.FetchedAt, t1)
		}
	}
}

func TestSlowPeerTimesOut(t *testing.T) {
	s := openTestStore(t)
	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "slow.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
				{DNSName: "fast.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(ctx context.Context, target string) ([]byte, error) {
			if strings.Contains(target, "slow.") {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return []byte(sampleTopology), nil
		},
	}

	start := time.Now()
	views, err := c.Views(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Views: %v", err)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("Views took %v, want <= 4s", elapsed)
	}
	if len(views) != 1 || views[0].Name != "fast" || views[0].State != "online" {
		t.Fatalf("views = %+v, want [fast online]", views)
	}
}

func TestDefaultFetcherTLSRedirectsAndSizeCap(t *testing.T) {
	mode := "ok"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "redirect":
			http.Redirect(w, r, "https://example.com/other", http.StatusFound)
		case "huge":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte("a"), (4<<20)+100))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(sampleTopology))
		}
	}))
	t.Cleanup(srv.Close)

	origClient := httpClient
	t.Cleanup(func() { httpClient = origClient })
	httpClient = srv.Client()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	// Valid response succeeds through default fetcher.
	body, err := defaultFetch(context.Background(), srv.URL+"/api/v1/topology")
	if err != nil {
		t.Fatalf("defaultFetch ok: %v", err)
	}
	if string(body) != sampleTopology {
		t.Fatalf("defaultFetch body = %s, want %s", body, sampleTopology)
	}

	// 302 redirect is an error.
	mode = "redirect"
	if _, err := defaultFetch(context.Background(), srv.URL+"/api/v1/topology"); err == nil {
		t.Fatal("expected error for 302 redirect, got nil")
	}

	// Over 4 MiB is an error.
	mode = "huge"
	if _, err := defaultFetch(context.Background(), srv.URL+"/api/v1/topology"); err == nil {
		t.Fatal("expected error for >4 MiB response, got nil")
	}

	// Also verify Collector uses defaultFetch when Fetch is nil.
	mode = "ok"
	s := openTestStore(t)
	c := &Collector{
		Owner: "owner@example.com",
		Port:  port,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: u.Hostname(), OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
	}
	views, err := c.Views(context.Background())
	if err != nil || len(views) != 1 || views[0].State != "online" {
		t.Fatalf("Collector with defaultFetch: views=%+v err=%v", views, err)
	}
}

func TestViewRemoteGrantsFiltersToSelf(t *testing.T) {
	s := openTestStore(t)
	topoWithGrants := `{"computers":[],"assistants":[],"models":[],"grants":[],"remoteGrants":[{"peer":"b.tail1.ts.net","agentId":"a1","policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny","permission-admin":"deny"}},{"peer":"other.tail1.ts.net","agentId":"a2","policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny","permission-admin":"deny"}}],"layout":{}}`

	c := &Collector{
		Self:  "b.tail1.ts.net",
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "c.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			return []byte(topoWithGrants), nil
		},
	}

	views, err := c.Views(context.Background())
	if err != nil || len(views) != 1 {
		t.Fatalf("Views: %+v, err=%v", views, err)
	}
	if len(views[0].RemoteGrants) != 1 || views[0].RemoteGrants[0].Peer != "b.tail1.ts.net" || views[0].RemoteGrants[0].AgentID != "a1" {
		t.Fatalf("RemoteGrants = %+v", views[0].RemoteGrants)
	}
}

func TestSetAndDeleteGrantForwardToPeerWithOrigin(t *testing.T) {
	s := openTestStore(t)
	var gotMethod, gotURL, gotOrigin, gotContentType string

	origClient := httpClient
	t.Cleanup(func() { httpClient = origClient })
	httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotMethod = r.Method
			gotURL = r.URL.String()
			gotOrigin = r.Header.Get("Origin")
			gotContentType = r.Header.Get("Content-Type")
			rec := httptest.NewRecorder()
			if r.Method == http.MethodPut {
				rec.Header().Set("Content-Type", "application/json")
				rec.WriteHeader(http.StatusOK)
				_, _ = rec.WriteString(`{"peer":"b.tail1.ts.net","agentId":"X","policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny","permission-admin":"deny"}}`)
			} else if r.Method == http.MethodDelete {
				rec.WriteHeader(http.StatusNoContent)
			}
			return rec.Result(), nil
		}),
	}

	c := &Collector{
		Self:  "b.tail1.ts.net",
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "c.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
	}

	rg, err := c.SetGrant(context.Background(), "c.tail1.ts.net", "X", ops.DefaultPolicy())
	if err != nil {
		t.Fatalf("SetGrant: %v", err)
	}
	if gotMethod != http.MethodPut || gotURL != "https://c.tail1.ts.net:8443/api/v1/remote-grants/b.tail1.ts.net/X" {
		t.Fatalf("got %s %s", gotMethod, gotURL)
	}
	if gotOrigin != "https://c.tail1.ts.net:8443" || gotContentType != "application/json" {
		t.Fatalf("headers: Origin=%q Content-Type=%q", gotOrigin, gotContentType)
	}
	if rg.Peer != "b.tail1.ts.net" || rg.AgentID != "X" {
		t.Fatalf("RemoteGrant = %+v", rg)
	}

	if err := c.DeleteGrant(context.Background(), "c.tail1.ts.net", "X"); err != nil {
		t.Fatalf("DeleteGrant: %v", err)
	}
	if gotMethod != http.MethodDelete || gotURL != "https://c.tail1.ts.net:8443/api/v1/remote-grants/b.tail1.ts.net/X" || gotOrigin != "https://c.tail1.ts.net:8443" {
		t.Fatalf("delete got %s %s Origin=%q", gotMethod, gotURL, gotOrigin)
	}

	// Unknown or invalid peer is rejected before network call.
	if _, err := c.SetGrant(context.Background(), "unknown.tail1.ts.net", "X", ops.DefaultPolicy()); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("unknown peer: %v", err)
	}
	if _, err := c.SetGrant(context.Background(), "../bad", "X", ops.DefaultPolicy()); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("bad peer name: %v", err)
	}
}

func TestClientsSkipsFailingPeerAndReleaseCallsDelete(t *testing.T) {
	s := openTestStore(t)
	topoGrantX := `{"computers":[],"assistants":[],"models":[],"grants":[],"remoteGrants":[{"peer":"b.tail1.ts.net","agentId":"X","policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny","permission-admin":"deny"}}],"layout":{}}`

	c := &Collector{
		Self:  "b.tail1.ts.net",
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "c.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
				{DNSName: "d.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			return []byte(topoGrantX), nil
		},
	}

	if _, err := c.Views(context.Background()); err != nil {
		t.Fatalf("Views: %v", err)
	}

	var releasedURL string
	origClient := httpClient
	t.Cleanup(func() { httpClient = origClient })
	httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Host == "c.tail1.ts.net:8443" && r.Method == http.MethodPost && r.URL.Path == "/api/v1/remote-clients" {
				return nil, errors.New("connection refused")
			}
			if r.Host == "d.tail1.ts.net:8443" && r.Method == http.MethodPost && r.URL.Path == "/api/v1/remote-clients" {
				rec := httptest.NewRecorder()
				rec.Header().Set("Content-Type", "application/json")
				rec.WriteHeader(http.StatusCreated)
				_, _ = rec.WriteString(`{"id":"rc-1","token":"tok-d","url":"https://d.tail1.ts.net:8443/mcp?computer=1"}`)
				return rec.Result(), nil
			}
			if r.Method == http.MethodDelete {
				releasedURL = r.URL.String()
				rec := httptest.NewRecorder()
				rec.WriteHeader(http.StatusNoContent)
				return rec.Result(), nil
			}
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
			return nil, nil
		}),
	}

	clients := c.Clients(context.Background(), "X")
	if len(clients) != 1 || clients[0].Peer != "d.tail1.ts.net" || clients[0].ID != "rc-1" || clients[0].Token != "tok-d" || clients[0].URL != "https://d.tail1.ts.net:8443/mcp?computer=1" {
		t.Fatalf("Clients = %+v", clients)
	}

	if err := c.Release(context.Background(), clients[0]); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if releasedURL != "https://d.tail1.ts.net:8443/api/v1/remote-clients/rc-1" {
		t.Fatalf("releasedURL = %q", releasedURL)
	}
}

func TestMonitorPluginMetricsFetch(t *testing.T) {
	s := openTestStore(t)
	topoMonitor := `{"computers":[],"assistants":[],"models":[],"grants":[],"layout":{},"node":{"plugins":["monitor"],"macs":[]}}`
	topoNoMonitor := `{"computers":[],"assistants":[],"models":[],"grants":[],"layout":{},"node":{"plugins":["wol"],"macs":[]}}`
	snapshotJSON := `{"cpuPercent":23.5,"memoryUsedBytes":6000000000,"memoryTotalBytes":16000000000,"disks":[]}`

	var (
		mu      sync.Mutex
		fetched []string
	)
	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "mon-ok.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
				{DNSName: "mon-fail.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
				{DNSName: "no-mon.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
			}, nil
		},
		Fetch: func(_ context.Context, target string) ([]byte, error) {
			mu.Lock()
			fetched = append(fetched, target)
			mu.Unlock()
			switch target {
			case "https://mon-ok.tail1.ts.net:8443/api/v1/topology":
				return []byte(topoMonitor), nil
			case "https://mon-ok.tail1.ts.net:8443/api/v1/metrics/snapshot":
				return []byte(snapshotJSON), nil
			case "https://mon-fail.tail1.ts.net:8443/api/v1/topology":
				return []byte(topoMonitor), nil
			case "https://mon-fail.tail1.ts.net:8443/api/v1/metrics/snapshot":
				return nil, errors.New("metrics endpoint error")
			case "https://no-mon.tail1.ts.net:8443/api/v1/topology":
				return []byte(topoNoMonitor), nil
			default:
				return nil, fmt.Errorf("unexpected URL %s", target)
			}
		},
	}

	views, err := c.Views(context.Background())
	if err != nil {
		t.Fatalf("Views: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("len(views) = %d, want 3", len(views))
	}
	// Sorted by name: mon-fail, mon-ok, no-mon.
	if views[0].Name != "mon-fail" || views[0].State != "online" || len(views[0].Metrics) != 0 {
		t.Fatalf("mon-fail view = %+v, want online with empty metrics", views[0])
	}
	if views[1].Name != "mon-ok" || views[1].State != "online" || string(views[1].Metrics) != snapshotJSON {
		t.Fatalf("mon-ok view = %+v, want metrics %s", views[1], snapshotJSON)
	}
	if views[2].Name != "no-mon" || views[2].State != "online" || len(views[2].Metrics) != 0 {
		t.Fatalf("no-mon view = %+v, want online with empty metrics", views[2])
	}
	for _, u := range fetched {
		if strings.Contains(u, "no-mon") && strings.Contains(u, "/metrics/snapshot") {
			t.Fatalf("unexpected metrics fetch for non-monitor peer: %s", u)
		}
	}
}

func TestMACsFromCachedTopology(t *testing.T) {
	s := openTestStore(t)
	topoWithMACs := `{"computers":[],"assistants":[],"models":[],"grants":[],"layout":{},"node":{"plugins":["wol"],"macs":["02:00:00:00:00:01","02:00:00:00:00:02"]}}`

	c := &Collector{
		Owner: "owner@example.com",
		Port:  8443,
		DB:    s.DB,
		List: func(context.Context) ([]tailscale.Peer, error) {
			return []tailscale.Peer{
				{DNSName: "desk.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: true},
				{DNSName: "uncached.tail1.ts.net", OS: "linux", OwnerLogin: "owner@example.com", Online: false},
			}, nil
		},
		Fetch: func(context.Context, string) ([]byte, error) {
			return []byte(topoWithMACs), nil
		},
	}

	if _, err := c.Views(context.Background()); err != nil {
		t.Fatalf("Views: %v", err)
	}

	macs, err := c.MACs(context.Background(), "desk.tail1.ts.net")
	if err != nil {
		t.Fatalf("MACs(desk): %v", err)
	}
	if len(macs) != 2 || macs[0] != "02:00:00:00:00:01" || macs[1] != "02:00:00:00:00:02" {
		t.Fatalf("MACs(desk) = %v, want 2 MACs", macs)
	}

	empty, err := c.MACs(context.Background(), "uncached.tail1.ts.net")
	if err != nil || len(empty) != 0 {
		t.Fatalf("MACs(uncached) = %v, err=%v, want empty nil", empty, err)
	}

	if _, err := c.MACs(context.Background(), "stranger.tail1.ts.net"); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("MACs(stranger) err = %v, want ErrUnknownPeer", err)
	}
}


