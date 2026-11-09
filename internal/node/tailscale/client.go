package tailscale

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	localAPIHost    = "local-tailscaled.sock"
	certRenewWindow = 14 * 24 * time.Hour
	maxResponseSize = 4 << 20
)

type Self struct {
	DNSName    string
	IPv4       netip.Addr
	OwnerLogin string
	Tagged     bool
}

type Peer struct {
	DNSName    string // trailing dot removed
	HostName   string
	OS         string
	OwnerLogin string // "" when tagged
	Tagged     bool
	Online     bool
}

type Caller struct {
	Login    string
	NodeName string
	NodeID   string
}

type Client struct {
	http *http.Client
}

func New(socket string) *Client {
	return NewWithTransport(defaultTransport(socket))
}

func NewWithTransport(rt http.RoundTripper) *Client {
	if rt == nil {
		rt = defaultTransport("")
	}
	return &Client{http: &http.Client{Transport: rt}}
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+localAPIHost+path, nil)
	if err != nil {
		return nil, err
	}
	req.Host = localAPIHost
	req.Header.Set("Sec-Tailscale", "localapi")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("localapi %s: status %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

type statusResponse struct {
	Self *struct {
		DNSName      string      `json:"DNSName"`
		TailscaleIPs []string    `json:"TailscaleIPs"`
		UserID       json.Number `json:"UserID"`
		Tags         []string    `json:"Tags"`
	} `json:"Self"`
	Peer map[string]struct {
		DNSName  string      `json:"DNSName"`
		HostName string      `json:"HostName"`
		OS       string      `json:"OS"`
		UserID   json.Number `json:"UserID"`
		Tags     []string    `json:"Tags"`
		Online   bool        `json:"Online"`
	} `json:"Peer"`
	User map[string]struct {
		LoginName string `json:"LoginName"`
	} `json:"User"`
}

func (c *Client) Peers(ctx context.Context) ([]Peer, error) {
	body, err := c.get(ctx, "/localapi/v0/status")
	if err != nil {
		return nil, err
	}
	var st statusResponse
	if err := json.Unmarshal(body, &st); err != nil {
		return nil, fmt.Errorf("decode tailscale status: %w", err)
	}
	peers := make([]Peer, 0, len(st.Peer))
	for _, p := range st.Peer {
		dnsName := strings.TrimSuffix(strings.TrimSpace(p.DNSName), ".")
		if dnsName == "" {
			continue
		}
		tagged := len(p.Tags) > 0
		ownerLogin := ""
		if !tagged {
			if u, ok := st.User[p.UserID.String()]; ok {
				ownerLogin = strings.TrimSpace(u.LoginName)
			}
		}
		peers = append(peers, Peer{
			DNSName:    dnsName,
			HostName:   strings.TrimSpace(p.HostName),
			OS:         strings.TrimSpace(p.OS),
			OwnerLogin: ownerLogin,
			Tagged:     tagged,
			Online:     p.Online,
		})
	}
	slices.SortFunc(peers, func(a, b Peer) int {
		return strings.Compare(a.DNSName, b.DNSName)
	})
	return peers, nil
}

func (c *Client) Self(ctx context.Context) (Self, error) {
	body, err := c.get(ctx, "/localapi/v0/status")
	if err != nil {
		return Self{}, err
	}
	var st statusResponse
	if err := json.Unmarshal(body, &st); err != nil {
		return Self{}, fmt.Errorf("decode tailscale status: %w", err)
	}
	if st.Self == nil {
		return Self{}, errors.New("tailscale status missing Self")
	}

	dnsName := strings.TrimSuffix(strings.TrimSpace(st.Self.DNSName), ".")
	if dnsName == "" {
		return Self{}, errors.New("tailscale status missing DNSName")
	}

	var ipv4 netip.Addr
	for _, raw := range st.Self.TailscaleIPs {
		if addr, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil && addr.Is4() {
			ipv4 = addr
			break
		}
	}
	if !ipv4.IsValid() {
		return Self{}, errors.New("tailscale status missing IPv4 address")
	}

	tagged := len(st.Self.Tags) > 0
	ownerLogin := ""
	if !tagged {
		if u, ok := st.User[st.Self.UserID.String()]; ok {
			ownerLogin = strings.TrimSpace(u.LoginName)
		}
	}

	return Self{
		DNSName:    dnsName,
		IPv4:       ipv4,
		OwnerLogin: ownerLogin,
		Tagged:     tagged,
	}, nil
}

type whoisResponse struct {
	Node struct {
		Name     string `json:"Name"`
		StableID string `json:"StableID"`
	} `json:"Node"`
	UserProfile struct {
		LoginName string `json:"LoginName"`
	} `json:"UserProfile"`
}

func (c *Client) WhoIs(ctx context.Context, remoteAddr string) (Caller, error) {
	if strings.TrimSpace(remoteAddr) == "" {
		return Caller{}, errors.New("empty remote address")
	}
	body, err := c.get(ctx, "/localapi/v0/whois?addr="+url.QueryEscape(remoteAddr))
	if err != nil {
		return Caller{}, err
	}
	var w whoisResponse
	if err := json.Unmarshal(body, &w); err != nil {
		return Caller{}, fmt.Errorf("decode tailscale whois: %w", err)
	}
	return Caller{
		Login:    strings.TrimSpace(w.UserProfile.LoginName),
		NodeName: strings.TrimSuffix(strings.TrimSpace(w.Node.Name), "."),
		NodeID:   strings.TrimSpace(w.Node.StableID),
	}, nil
}

func (c *Client) Certificate(ctx context.Context, domain string) (tls.Certificate, error) {
	domain = strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if domain == "" {
		return tls.Certificate{}, errors.New("empty certificate domain")
	}
	body, err := c.get(ctx, "/localapi/v0/cert/"+url.PathEscape(domain)+"?type=pair")
	if err != nil {
		return tls.Certificate{}, err
	}
	cert, err := tls.X509KeyPair(body, body)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse tailscale certificate pair: %w", err)
	}
	if cert.Leaf == nil && len(cert.Certificate) > 0 {
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return tls.Certificate{}, fmt.Errorf("parse tailscale leaf certificate: %w", err)
		}
		cert.Leaf = leaf
	}
	return cert, nil
}

func (c *Client) TLSConfig(domain string) *tls.Config {
	var (
		mu     sync.Mutex
		cached *tls.Certificate
	)
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			mu.Lock()
			defer mu.Unlock()
			if cached != nil && cached.Leaf != nil && time.Until(cached.Leaf.NotAfter) > certRenewWindow {
				return cached, nil
			}
			ctx := context.Background()
			if hello != nil && hello.Context() != nil {
				ctx = hello.Context()
			}
			cert, err := c.Certificate(ctx, domain)
			if err != nil {
				// A failed early renewal must not break handshakes while the cached certificate is still valid.
				if cached != nil && cached.Leaf != nil && time.Now().Before(cached.Leaf.NotAfter) {
					return cached, nil
				}
				return nil, err
			}
			cached = &cert
			return cached, nil
		},
	}
}
