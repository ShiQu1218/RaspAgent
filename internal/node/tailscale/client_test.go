package tailscale

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newFakeLocalAPI(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	return NewWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Host != "local-tailscaled.sock" {
			t.Errorf("unexpected Host %q, want local-tailscaled.sock", r.Host)
		}
		if got := r.Header.Get("Sec-Tailscale"); got != "localapi" {
			t.Errorf("unexpected Sec-Tailscale header %q, want localapi", got)
		}
		rec := httptest.NewRecorder()
		h(rec, r)
		return rec.Result(), nil
	}))
}

func TestSelfReadsOwnerAndAddress(t *testing.T) {
	t.Run("user-owned", func(t *testing.T) {
		c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/status" {
				t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"Self": {
					"DNSName": "desk.tailnet.ts.net.",
					"TailscaleIPs": ["fd7a:115c:a1e0::1", "100.64.0.10"],
					"UserID": 101
				},
				"User": {
					"101": {
						"LoginName": "owner@example.com"
					}
				}
			}`))
		})

		self, err := c.Self(context.Background())
		if err != nil {
			t.Fatalf("Self returned error: %v", err)
		}
		if self.DNSName != "desk.tailnet.ts.net" {
			t.Errorf("DNSName = %q, want desk.tailnet.ts.net", self.DNSName)
		}
		if self.IPv4 != netip.MustParseAddr("100.64.0.10") {
			t.Errorf("IPv4 = %v, want 100.64.0.10", self.IPv4)
		}
		if self.OwnerLogin != "owner@example.com" {
			t.Errorf("OwnerLogin = %q, want owner@example.com", self.OwnerLogin)
		}
		if self.Tagged {
			t.Errorf("Tagged = true, want false")
		}
	})

	t.Run("tagged", func(t *testing.T) {
		c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/status" {
				t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"Self": {
					"DNSName": "srv.tailnet.ts.net.",
					"TailscaleIPs": ["100.64.0.20", "fd7a:115c:a1e0::2"],
					"UserID": 202,
					"Tags": ["tag:node"]
				},
				"User": {
					"202": {
						"LoginName": "tagged-devices"
					}
				}
			}`))
		})

		self, err := c.Self(context.Background())
		if err != nil {
			t.Fatalf("Self returned error: %v", err)
		}
		if self.DNSName != "srv.tailnet.ts.net" {
			t.Errorf("DNSName = %q, want srv.tailnet.ts.net", self.DNSName)
		}
		if self.IPv4 != netip.MustParseAddr("100.64.0.20") {
			t.Errorf("IPv4 = %v, want 100.64.0.20", self.IPv4)
		}
		if self.OwnerLogin != "" {
			t.Errorf("OwnerLogin = %q, want empty string for tagged node", self.OwnerLogin)
		}
		if !self.Tagged {
			t.Errorf("Tagged = false, want true")
		}
	})
}

func TestWhoIsReturnsLogin(t *testing.T) {
	c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/whois" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
		if got := r.URL.Query().Get("addr"); got != "100.64.0.9:52341" {
			t.Fatalf("addr query = %q, want 100.64.0.9:52341", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Node": {
				"Name": "phone.tailnet.ts.net.",
				"StableID": "nStable99"
			},
			"UserProfile": {
				"LoginName": "owner@example.com"
			}
		}`))
	})

	caller, err := c.WhoIs(context.Background(), "100.64.0.9:52341")
	if err != nil {
		t.Fatalf("WhoIs returned error: %v", err)
	}
	if caller.Login != "owner@example.com" {
		t.Errorf("Login = %q, want owner@example.com", caller.Login)
	}
	if caller.NodeName != "phone.tailnet.ts.net" {
		t.Errorf("NodeName = %q, want phone.tailnet.ts.net", caller.NodeName)
	}
	if caller.NodeID != "nStable99" {
		t.Errorf("NodeID = %q, want nStable99", caller.NodeID)
	}
}

func TestWhoIsErrorOnUnknownPeer(t *testing.T) {
	c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no match for IP:port", http.StatusNotFound)
	})

	_, err := c.WhoIs(context.Background(), "100.64.0.99:12345")
	if err == nil {
		t.Fatal("expected error for 404 response, got nil")
	}
}

func generateTestCertPEM(t *testing.T, domain string, serial int64, notAfter time.Time) []byte {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: domain},
		DNSNames:     []string{domain},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	var out []byte
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})...)
	return out
}

func TestCertificateParsesPair(t *testing.T) {
	pairPEM := generateTestCertPEM(t, "desk.tailnet.ts.net", 1, time.Now().Add(30*24*time.Hour))
	c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/cert/desk.tailnet.ts.net" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
		if got := r.URL.Query().Get("type"); got != "pair" {
			t.Fatalf("type query = %q, want pair", got)
		}
		_, _ = w.Write(pairPEM)
	})

	cert, err := c.Certificate(context.Background(), "desk.tailnet.ts.net")
	if err != nil {
		t.Fatalf("Certificate returned error: %v", err)
	}
	if len(cert.Certificate) != 1 {
		t.Fatalf("len(Certificate) = %d, want 1", len(cert.Certificate))
	}
	if cert.PrivateKey == nil {
		t.Fatal("PrivateKey is nil")
	}
	if cert.Leaf == nil {
		t.Fatal("Leaf is nil")
	}
	if len(cert.Leaf.DNSNames) != 1 || cert.Leaf.DNSNames[0] != "desk.tailnet.ts.net" {
		t.Errorf("Leaf.DNSNames = %v, want [desk.tailnet.ts.net]", cert.Leaf.DNSNames)
	}
}

func TestTLSConfigRefreshesNearExpiry(t *testing.T) {
	var fetches atomic.Int32
	shortCert := generateTestCertPEM(t, "desk.tailnet.ts.net", 1, time.Now().Add(10*24*time.Hour))
	longCert := generateTestCertPEM(t, "desk.tailnet.ts.net", 2, time.Now().Add(60*24*time.Hour))

	c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		n := fetches.Add(1)
		if n == 1 {
			_, _ = w.Write(shortCert)
			return
		}
		_, _ = w.Write(longCert)
	})

	cfg := c.TLSConfig("desk.tailnet.ts.net")
	if cfg == nil || cfg.GetCertificate == nil {
		t.Fatal("TLSConfig returned nil or missing GetCertificate")
	}

	first, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "desk.tailnet.ts.net"})
	if err != nil {
		t.Fatalf("first GetCertificate error: %v", err)
	}
	if first.Leaf == nil || first.Leaf.SerialNumber.Int64() != 1 {
		t.Fatalf("first cert serial = %v, want 1", first.Leaf)
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetches after first call = %d, want 1", got)
	}

	// First cert expires in 10 days (< 14 days), so second call must refresh.
	second, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "desk.tailnet.ts.net"})
	if err != nil {
		t.Fatalf("second GetCertificate error: %v", err)
	}
	if second.Leaf == nil || second.Leaf.SerialNumber.Int64() != 2 {
		t.Fatalf("second cert serial = %v, want 2", second.Leaf)
	}
	if got := fetches.Load(); got != 2 {
		t.Fatalf("fetches after second call = %d, want 2", got)
	}

	// Second cert expires in 60 days (> 14 days), so third call must use cache.
	third, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "desk.tailnet.ts.net"})
	if err != nil {
		t.Fatalf("third GetCertificate error: %v", err)
	}
	if third.Leaf == nil || third.Leaf.SerialNumber.Int64() != 2 {
		t.Fatalf("third cert serial = %v, want 2", third.Leaf)
	}
	if got := fetches.Load(); got != 2 {
		t.Fatalf("fetches after third call = %d, want 2 (cached)", got)
	}
}

func TestTLSConfigKeepsValidCertWhenRenewalFails(t *testing.T) {
	var fetches atomic.Int32
	shortCert := generateTestCertPEM(t, "desk.tailnet.ts.net", 1, time.Now().Add(10*24*time.Hour))
	c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if fetches.Add(1) == 1 {
			_, _ = w.Write(shortCert)
			return
		}
		http.Error(w, "acme down", http.StatusInternalServerError)
	})
	cfg := c.TLSConfig("desk.tailnet.ts.net")
	if _, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "desk.tailnet.ts.net"}); err != nil {
		t.Fatal(err)
	}
	again, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "desk.tailnet.ts.net"})
	if err != nil || again.Leaf.SerialNumber.Int64() != 1 || fetches.Load() != 2 {
		t.Fatalf("renewal failure: cert=%v err=%v fetches=%d", again, err, fetches.Load())
	}
}

func TestPeers(t *testing.T) {
	c := newFakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/status" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Self": {
				"DNSName": "desk.tailnet.ts.net.",
				"TailscaleIPs": ["100.64.0.10"],
				"UserID": 101
			},
			"Peer": {
				"nodekey:z": {
					"DNSName": "srv.tailnet.ts.net.",
					"HostName": "srv",
					"OS": "linux",
					"UserID": 202,
					"Tags": ["tag:node"],
					"Online": true
				},
				"nodekey:a": {
					"DNSName": "box.tailnet.ts.net.",
					"HostName": "box",
					"OS": "windows",
					"UserID": 101,
					"Online": true
				},
				"nodekey:m": {
					"DNSName": "nas.tailnet.ts.net.",
					"HostName": "nas",
					"OS": "linux",
					"UserID": 101,
					"Online": false
				},
				"nodekey:empty": {
					"DNSName": "",
					"HostName": "ghost",
					"OS": "linux",
					"UserID": 101,
					"Online": true
				}
			},
			"User": {
				"101": {"LoginName": "owner@example.com"},
				"202": {"LoginName": "tagged-devices"}
			}
		}`))
	})

	peers, err := c.Peers(context.Background())
	if err != nil {
		t.Fatalf("Peers returned error: %v", err)
	}
	want := []Peer{
		{
			DNSName:    "box.tailnet.ts.net",
			HostName:   "box",
			OS:         "windows",
			OwnerLogin: "owner@example.com",
			Tagged:     false,
			Online:     true,
		},
		{
			DNSName:    "nas.tailnet.ts.net",
			HostName:   "nas",
			OS:         "linux",
			OwnerLogin: "owner@example.com",
			Tagged:     false,
			Online:     false,
		},
		{
			DNSName:    "srv.tailnet.ts.net",
			HostName:   "srv",
			OS:         "linux",
			OwnerLogin: "",
			Tagged:     true,
			Online:     true,
		},
	}
	if len(peers) != len(want) {
		t.Fatalf("len(peers) = %d, want %d: %+v", len(peers), len(want), peers)
	}
	for i := range want {
		if peers[i] != want[i] {
			t.Errorf("peers[%d] = %+v, want %+v", i, peers[i], want[i])
		}
	}
}

