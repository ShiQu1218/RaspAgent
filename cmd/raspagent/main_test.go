package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func httpResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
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

func selfSignedPair(t *testing.T, dnsName string, ip netip.Addr) ([]byte, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		IPAddresses:  []net.IP{net.IP(ip.AsSlice())},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(60 * 24 * time.Hour),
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
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return append(certPEM, keyPEM...), pool
}

func TestConfigValidation(t *testing.T) {
	cfg, err := readConfig(strings.NewReader("data_dir: /var/lib/raspagent\n"))
	if err != nil {
		t.Fatalf("valid default config failed: %v", err)
	}
	if cfg.DataDir != "/var/lib/raspagent" || cfg.Port != 8443 || cfg.MCPPort != 8444 || cfg.OwnerLogin != "" || cfg.TailscaleSocket != "" {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	custom, err := readConfig(strings.NewReader("data_dir: /var/lib/raspagent\nport: 9443\nmcp_port: 9444\nowner_login: owner@example.com\ntailscale_socket: /tmp/ts.sock\n"))
	if err != nil {
		t.Fatalf("valid custom config failed: %v", err)
	}
	if custom.Port != 9443 || custom.MCPPort != 9444 || custom.OwnerLogin != "owner@example.com" || custom.TailscaleSocket != "/tmp/ts.sock" {
		t.Fatalf("unexpected custom config: %+v", custom)
	}

	for _, invalid := range []string{
		"",
		"data_dir: [\n",
		"port: 8443\n",
		"data_dir: relative/path\n",
		"data_dir: ./data\n",
		"data_dir: /var/lib/raspagent\nport: 0\n",
		"data_dir: /var/lib/raspagent\nport: -1\n",
		"data_dir: /var/lib/raspagent\nport: 65536\n",
		"data_dir: /var/lib/raspagent\nmcp_port: 0\n",
		"data_dir: /var/lib/raspagent\nmcp_port: -1\n",
		"data_dir: /var/lib/raspagent\nmcp_port: 70000\n",
		"data_dir: /var/lib/raspagent\nport: 8443\nmcp_port: 8443\n",
		"data_dir: /var/lib/raspagent\nunknown_key: true\n",
		"data_dir: /var/lib/raspagent\n---\ndata_dir: /var/lib/raspagent\n",
	} {
		if _, err := readConfig(strings.NewReader(invalid)); err == nil {
			t.Errorf("accepted invalid config: %q", invalid)
		}
	}
}

func TestRunFailsOnTaggedWithoutOwner(t *testing.T) {
	origClient := newTailscaleClient
	t.Cleanup(func() { newTailscaleClient = origClient })
	newTailscaleClient = func(string) *tailscale.Client {
		return tailscale.NewWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/localapi/v0/status" {
				return httpResponse(http.StatusOK, `{
					"Self": {
						"DNSName": "node.example.ts.net.",
						"TailscaleIPs": ["100.64.0.5"],
						"UserID": 0,
						"Tags": ["tag:server"]
					},
					"User": {}
				}`), nil
			}
			return httpResponse(http.StatusNotFound, "not found"), nil
		}))
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "node.yaml")
	if err := os.WriteFile(cfgPath, fmt.Appendf(nil, "data_dir: %q\n", filepath.Join(dir, "data")), 0600); err != nil {
		t.Fatal(err)
	}

	err := run(context.Background(), []string{"run", "--config", cfgPath})
	if err == nil {
		t.Fatal("expected error for tagged node without owner_login")
	}
	if !strings.Contains(err.Error(), "owner_login") {
		t.Fatalf("error = %q, want mention of owner_login", err.Error())
	}
	if strings.Contains(err.Error(), "\n") {
		t.Fatalf("error must be one line: %q", err.Error())
	}
}

func TestRunFailsWhenLocalAPIDown(t *testing.T) {
	origClient := newTailscaleClient
	t.Cleanup(func() { newTailscaleClient = origClient })
	newTailscaleClient = func(string) *tailscale.Client {
		return tailscale.NewWithTransport(roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial unix /var/run/tailscale/tailscaled.sock: connect: no such file or directory")
		}))
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "node.yaml")
	if err := os.WriteFile(cfgPath, fmt.Appendf(nil, "data_dir: %q\n", filepath.Join(dir, "data")), 0600); err != nil {
		t.Fatal(err)
	}

	err := run(context.Background(), []string{"run", "--config", cfgPath})
	if err == nil {
		t.Fatal("expected error when LocalAPI is down")
	}
	if !strings.Contains(err.Error(), "tailscale up") {
		t.Fatalf("error = %q, want mention of 'tailscale up'", err.Error())
	}
	if strings.Contains(err.Error(), "\n") {
		t.Fatalf("error must be one line: %q", err.Error())
	}

	// Certificate disabled on tailnet also fails with the fix-it message.
	newTailscaleClient = func(string) *tailscale.Client {
		return tailscale.NewWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/localapi/v0/status" {
				return httpResponse(http.StatusOK, `{
					"Self": {
						"DNSName": "node.example.ts.net.",
						"TailscaleIPs": ["100.64.0.5"],
						"UserID": 1
					},
					"User": {
						"1": {"LoginName": "owner@example.com"}
					}
				}`), nil
			}
			return httpResponse(http.StatusForbidden, "HTTPS cert support is not enabled"), nil
		}))
	}
	certErr := run(context.Background(), []string{"run", "--config", cfgPath})
	if certErr == nil || !strings.Contains(certErr.Error(), "enable HTTPS certificates") || strings.Contains(certErr.Error(), "\n") {
		t.Fatalf("cert error = %v, want one-line fix-it message", certErr)
	}

	for _, badArgs := range [][]string{nil, {"unknown"}, {"run"}, {"run", "--unknown"}, {"run", "--config", cfgPath, "extra"}, {"helper", "extra"}, {"service", "extra"}} {
		if err := run(context.Background(), badArgs); err == nil {
			t.Errorf("accepted invalid args: %v", badArgs)
		}
	}
}

func TestRunServesSiteAndMCP(t *testing.T) {
	bindIP := netip.MustParseAddr("127.0.0.2")
	pairPEM, pool := selfSignedPair(t, "node.example.ts.net", bindIP)

	origClient := newTailscaleClient
	origIPHook := listenIPOverride
	t.Cleanup(func() {
		newTailscaleClient = origClient
		listenIPOverride = origIPHook
	})

	newTailscaleClient = func(string) *tailscale.Client {
		return tailscale.NewWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/localapi/v0/status":
				return httpResponse(http.StatusOK, `{
					"Self": {
						"DNSName": "node.example.ts.net.",
						"TailscaleIPs": ["100.64.0.5"],
						"UserID": 1
					},
					"User": {
						"1": {"LoginName": "owner@example.com"}
					}
				}`), nil
			case "/localapi/v0/cert/node.example.ts.net":
				return httpResponse(http.StatusOK, string(pairPEM)), nil
			case "/localapi/v0/whois":
				return httpResponse(http.StatusOK, `{
					"Node": {"Name": "phone.example.ts.net.", "StableID": "n1"},
					"UserProfile": {"LoginName": "owner@example.com"}
				}`), nil
			default:
				return httpResponse(http.StatusNotFound, "not found"), nil
			}
		}))
	}
	listenIPOverride = func(ip netip.Addr) netip.Addr {
		if ip == netip.MustParseAddr("100.64.0.5") {
			return bindIP
		}
		return ip
	}

	sitePort := freePort(t, bindIP.String())
	mcpPort := freePort(t, "127.0.0.1")

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cfgPath := filepath.Join(dir, "node.yaml")
	cfgContent := fmt.Sprintf("data_dir: %q\nport: %d\nmcp_port: %d\n", dataDir, sitePort, mcpPort)
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"run", "--config", cfgPath})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run returned error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("run did not exit after context cancellation")
		}
	})

	siteAddr := net.JoinHostPort(bindIP.String(), strconv.Itoa(sitePort))
	mcpAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(mcpPort))

	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 50 * time.Millisecond}, "tcp", siteAddr, &tls.Config{
			RootCAs:    pool,
			ServerName: "node.example.ts.net",
		})
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("site listener %s did not become ready: %v", siteAddr, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		conn, err := net.DialTimeout("tcp", mcpAddr, 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("MCP listener %s did not become ready: %v", mcpAddr, err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	siteClient := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, siteAddr)
			},
			TLSClientConfig: &tls.Config{
				RootCAs:    pool,
				ServerName: "node.example.ts.net",
			},
		},
	}

	siteOrigin := fmt.Sprintf("https://node.example.ts.net:%d", sitePort)
	resp, err := siteClient.Get(siteOrigin + "/api/v1/status")
	if err != nil {
		t.Fatalf("GET /api/v1/status: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/status = %d, want 200: %s", resp.StatusCode, body)
	}

	respPeers, err := siteClient.Get(siteOrigin + "/api/v1/peers")
	if err != nil {
		t.Fatalf("GET /api/v1/peers: %v", err)
	}
	peersBody, _ := io.ReadAll(respPeers.Body)
	_ = respPeers.Body.Close()
	if respPeers.StatusCode != http.StatusOK || strings.TrimSpace(string(peersBody)) != "[]" {
		t.Fatalf("GET /api/v1/peers = %d, want 200 []: %s", respPeers.StatusCode, peersBody)
	}

	// Verify in-process agent API is wired as computer 1 by replacing and reading shares.
	shareRoot := t.TempDir()
	putShares, err := http.NewRequest(http.MethodPut, siteOrigin+"/api/v1/shares", strings.NewReader(fmt.Sprintf(`[{"name":"docs","path":%q}]`, shareRoot)))
	if err != nil {
		t.Fatal(err)
	}
	putShares.Header.Set("Origin", siteOrigin)
	putShares.Header.Set("Content-Type", "application/json")
	respShares, err := siteClient.Do(putShares)
	if err != nil {
		t.Fatalf("PUT /api/v1/shares: %v", err)
	}
	sharesBody, _ := io.ReadAll(respShares.Body)
	_ = respShares.Body.Close()
	if respShares.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/shares = %d, want 200: %s", respShares.StatusCode, sharesBody)
	}

	// Loopback /mcp without token -> 401.
	reqMCP, err := http.NewRequest(http.MethodPost, "http://"+mcpAddr+"/mcp", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	reqMCP.Header.Set("Content-Type", "application/json")
	respMCP, err := http.DefaultClient.Do(reqMCP)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	_, _ = io.Copy(io.Discard, respMCP.Body)
	_ = respMCP.Body.Close()
	if respMCP.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /mcp without token = %d, want 401", respMCP.StatusCode)
	}
}

func TestServiceLogRotation(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "node.log")

	// At or below 5 MiB: preserved as-is and appended to.
	initial := make([]byte, serviceLogMaxBytes)
	for i := range initial {
		initial[i] = byte('a' + (i % 26))
	}
	if err := os.WriteFile(logPath, initial, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := rotateServiceLog(logPath)
	if err != nil {
		t.Fatalf("rotateServiceLog at 5 MiB: %v", err)
	}
	if _, err := f.WriteString("tail-line\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != serviceLogMaxBytes+len("tail-line\n") {
		t.Fatalf("size after append = %d, want %d", len(got), serviceLogMaxBytes+len("tail-line\n"))
	}

	// Above 5 MiB: truncated to the last 1 MiB at start-up, then appended to.
	oversized := make([]byte, serviceLogMaxBytes+4096)
	for i := range oversized {
		oversized[i] = byte('A' + (i % 26))
	}
	wantTail := append([]byte(nil), oversized[len(oversized)-serviceLogKeepBytes:]...)
	if err := os.WriteFile(logPath, oversized, 0600); err != nil {
		t.Fatal(err)
	}

	f, err = rotateServiceLog(logPath)
	if err != nil {
		t.Fatalf("rotateServiceLog above 5 MiB: %v", err)
	}
	if _, err := f.WriteString("after-rotate\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	rotated, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	want := append(wantTail, []byte("after-rotate\n")...)
	if len(rotated) != len(want) || string(rotated) != string(want) {
		t.Fatalf("rotated log mismatch: got %d bytes, want %d bytes", len(rotated), len(want))
	}
}
