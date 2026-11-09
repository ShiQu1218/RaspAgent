package node

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/server"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

type runningNode struct {
	siteURL    string
	mcpURL     string
	siteIP     netip.Addr
	sitePort   int
	mcpPort    int
	httpClient *http.Client
}

func freePort(t *testing.T, host string) int {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("find free port on %s: %v", host, err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func selfSignedTLS(t *testing.T, ip netip.Addr) (*tls.Config, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "desk.tailnet.ts.net"},
		DNSNames:     []string{"desk.tailnet.ts.net"},
		IPAddresses:  []net.IP{net.IP(ip.AsSlice())},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
		Leaf:        leaf,
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}, pool
}

func startTestNode(t *testing.T, ip netip.Addr, whois func(context.Context, string) (string, error)) runningNode {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	sitePort := freePort(t, ip.String())
	mcpPort := freePort(t, "127.0.0.1")
	if ip == netip.MustParseAddr("127.0.0.1") && sitePort == mcpPort {
		mcpPort = freePort(t, "127.0.0.1")
	}

	siteURL := fmt.Sprintf("https://%s", net.JoinHostPort(ip.String(), strconv.Itoa(sitePort)))
	mcpURL := fmt.Sprintf("http://127.0.0.1:%d", mcpPort)
	tlsCfg, pool := selfSignedTLS(t, ip)

	h := server.New(server.Deps{
		Store:        s,
		HubURL:       mcpURL,
		Origin:       siteURL,
		Owner:        "owner@example.com",
		IdentityMode: identity.ModeTailnet,
		WhoIs:        whois,
	})
	site := identity.TailnetMiddleware("owner@example.com", siteURL, whois)(h)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, site, h, Listen{
			IP:      ip,
			Port:    sitePort,
			MCPPort: mcpPort,
			TLS:     tlsCfg,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve returned error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("Serve did not exit after context cancellation")
		}
	})

	waitForTLS(t, net.JoinHostPort(ip.String(), strconv.Itoa(sitePort)), pool)
	waitForTCP(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(mcpPort)))

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs: pool,
			},
		},
	}
	return runningNode{
		siteURL:    siteURL,
		mcpURL:     mcpURL,
		siteIP:     ip,
		sitePort:   sitePort,
		mcpPort:    mcpPort,
		httpClient: client,
	}
}

func waitForTLS(t *testing.T, addr string, pool *x509.CertPool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 50 * time.Millisecond}, "tcp", addr, &tls.Config{RootCAs: pool})
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("TLS listener %s did not become ready", addr)
}

func waitForTCP(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("listener %s did not become ready", addr)
}

func TestTailnetOwnerAccepted(t *testing.T) {
	n := startTestNode(t, netip.MustParseAddr("127.0.0.1"), func(_ context.Context, remoteAddr string) (string, error) {
		if _, _, err := net.SplitHostPort(remoteAddr); err != nil {
			return "", fmt.Errorf("invalid remoteAddr %q: %w", remoteAddr, err)
		}
		return "owner@example.com", nil
	})

	resp, err := n.httpClient.Get(n.siteURL + "/api/v1/status")
	if err != nil {
		t.Fatalf("GET /api/v1/status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, body)
	}
}

func TestTailnetOtherLoginForbidden(t *testing.T) {
	n := startTestNode(t, netip.MustParseAddr("127.0.0.1"), func(context.Context, string) (string, error) {
		return "other@example.com", nil
	})

	resp, err := n.httpClient.Get(n.siteURL + "/api/v1/status")
	if err != nil {
		t.Fatalf("GET /api/v1/status: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"owner_required"`) {
		t.Fatalf("body = %s, want owner_required", body)
	}
}

func TestTailnetWhoisFailureForbidden(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	n := startTestNode(t, netip.MustParseAddr("127.0.0.1"), func(context.Context, string) (string, error) {
		if down.Load() {
			return "", errors.New("tailscaled socket unreachable")
		}
		return "owner@example.com", nil
	})

	// While Tailscale is stopped, whois fails -> 403 without leaking internal error details.
	resp1, err := n.httpClient.Get(n.siteURL + "/api/v1/status")
	if err != nil {
		t.Fatalf("GET /api/v1/status while whois failing: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", resp1.StatusCode, body1)
	}
	if !strings.Contains(string(body1), `"owner_required"`) {
		t.Fatalf("body = %s, want owner_required", body1)
	}
	if strings.Contains(string(body1), "tailscaled socket unreachable") {
		t.Fatalf("internal whois failure leaked: %s", body1)
	}

	// Node keeps running and recovers as soon as Tailscale returns.
	down.Store(false)
	resp2, err := n.httpClient.Get(n.siteURL + "/api/v1/status")
	if err != nil {
		t.Fatalf("GET /api/v1/status after recovery: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("status after recovery = %d, want 200: %s", resp2.StatusCode, body2)
	}
}

func TestTailnetIgnoresIdentityHeaders(t *testing.T) {
	n := startTestNode(t, netip.MustParseAddr("127.0.0.1"), func(context.Context, string) (string, error) {
		return "other@example.com", nil
	})

	req, err := http.NewRequest(http.MethodGet, n.siteURL+"/api/v1/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Tailscale-User-Login", "owner@example.com")
	resp, err := n.httpClient.Do(req)
	if err != nil {
		t.Fatalf("GET with forged Tailscale-User-Login: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"owner_required"`) {
		t.Fatalf("status = %d, body = %s; want 403 owner_required", resp.StatusCode, body)
	}
}

func TestTailnetOriginRequiredForWrites(t *testing.T) {
	n := startTestNode(t, netip.MustParseAddr("127.0.0.1"), func(context.Context, string) (string, error) {
		return "owner@example.com", nil
	})

	// POST without Origin is rejected with 403 invalid_origin.
	reqNoOrigin, err := http.NewRequest(http.MethodPost, n.siteURL+"/api/v1/ai-clients", strings.NewReader(`{"name":"local"}`))
	if err != nil {
		t.Fatal(err)
	}
	reqNoOrigin.Header.Set("Content-Type", "application/json")
	resp1, err := n.httpClient.Do(reqNoOrigin)
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusForbidden || !strings.Contains(string(body1), `"invalid_origin"`) {
		t.Fatalf("POST without Origin: status = %d, body = %s", resp1.StatusCode, body1)
	}

	// POST with wrong Origin is rejected with 403 invalid_origin.
	reqBadOrigin, err := http.NewRequest(http.MethodPost, n.siteURL+"/api/v1/ai-clients", strings.NewReader(`{"name":"local"}`))
	if err != nil {
		t.Fatal(err)
	}
	reqBadOrigin.Header.Set("Content-Type", "application/json")
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	resp2, err := n.httpClient.Do(reqBadOrigin)
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden || !strings.Contains(string(body2), `"invalid_origin"`) {
		t.Fatalf("POST with evil Origin: status = %d, body = %s", resp2.StatusCode, body2)
	}

	// POST with matching Origin succeeds.
	reqOK, err := http.NewRequest(http.MethodPost, n.siteURL+"/api/v1/ai-clients", strings.NewReader(`{"name":"local"}`))
	if err != nil {
		t.Fatal(err)
	}
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("Origin", n.siteURL)
	resp3, err := n.httpClient.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusCreated {
		t.Fatalf("POST with matching Origin: status = %d, body = %s", resp3.StatusCode, body3)
	}
}

func TestLoopbackServesOnlyMCP(t *testing.T) {
	// Bind site to 127.0.0.2 so 127.0.0.1:<sitePort> is not bound on loopback.
	n := startTestNode(t, netip.MustParseAddr("127.0.0.2"), func(context.Context, string) (string, error) {
		return "owner@example.com", nil
	})

	// Website port must not be bound on 127.0.0.1 at all.
	if conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(n.sitePort)), 200*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatalf("website port %d is reachable on 127.0.0.1", n.sitePort)
	}

	// GET /api/v1/status on loopback MCP listener -> 404.
	respStatus, err := http.Get(n.mcpURL + "/api/v1/status")
	if err != nil {
		t.Fatalf("GET /api/v1/status on MCP port: %v", err)
	}
	_, _ = io.Copy(io.Discard, respStatus.Body)
	_ = respStatus.Body.Close()
	if respStatus.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /api/v1/status on MCP port = %d, want 404", respStatus.StatusCode)
	}

	// GET / on loopback MCP listener -> 404.
	respRoot, err := http.Get(n.mcpURL + "/")
	if err != nil {
		t.Fatalf("GET / on MCP port: %v", err)
	}
	_, _ = io.Copy(io.Discard, respRoot.Body)
	_ = respRoot.Body.Close()
	if respRoot.StatusCode != http.StatusNotFound {
		t.Fatalf("GET / on MCP port = %d, want 404", respRoot.StatusCode)
	}

	// /mcp without token -> 401 even when forging Tailscale-User-Login: owner@example.com.
	reqMCP, err := http.NewRequest(http.MethodPost, n.mcpURL+"/mcp", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	reqMCP.Header.Set("Tailscale-User-Login", "owner@example.com")
	reqMCP.Header.Set("Content-Type", "application/json")
	respMCP, err := http.DefaultClient.Do(reqMCP)
	if err != nil {
		t.Fatalf("POST /mcp on MCP port: %v", err)
	}
	_, _ = io.Copy(io.Discard, respMCP.Body)
	_ = respMCP.Body.Close()
	if respMCP.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/mcp without token = %d, want 401", respMCP.StatusCode)
	}
}

func TestNonOwnerGetsNoAppShell(t *testing.T) {
	n := startTestNode(t, netip.MustParseAddr("127.0.0.1"), func(context.Context, string) (string, error) {
		return "other@example.com", nil
	})

	for _, path := range []string{"/", "/settings", "/api/v1/status", "/api/v1/setup"} {
		resp, err := n.httpClient.Get(n.siteURL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403: %s", path, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), `"owner_required"`) {
			t.Fatalf("GET %s: body = %s, want owner_required", path, body)
		}
		if strings.Contains(strings.ToLower(string(body)), "<!doctype html>") || strings.Contains(string(body), "<html") {
			t.Fatalf("GET %s leaked app shell HTML to non-owner: %s", path, body)
		}
	}
}

func TestResolveOwner(t *testing.T) {
	owner, err := ResolveOwner("", tailscale.Self{OwnerLogin: "owner@example.com", Tagged: false})
	if err != nil || owner != "owner@example.com" {
		t.Fatalf("user-owned default: owner = %q, err = %v", owner, err)
	}

	owner, err = ResolveOwner("override@example.com", tailscale.Self{OwnerLogin: "owner@example.com", Tagged: false})
	if err != nil || owner != "override@example.com" {
		t.Fatalf("configured override: owner = %q, err = %v", owner, err)
	}

	owner, err = ResolveOwner("tag-owner@example.com", tailscale.Self{Tagged: true})
	if err != nil || owner != "tag-owner@example.com" {
		t.Fatalf("tagged with owner_login: owner = %q, err = %v", owner, err)
	}

	if _, err := ResolveOwner("", tailscale.Self{Tagged: true}); err == nil {
		t.Fatal("expected error for tagged node without owner_login")
	}
}
