package peers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

const (
	maxPeers         = 64
	peerFetchTimeout = 3 * time.Second
	maxTopologyBytes = 4 << 20
	maxResponseBytes = 1 << 20
)

var ErrUnknownPeer = errors.New("unknown peer")

var httpClient = &http.Client{
	Timeout: peerFetchTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type View struct {
	Name         string               `json:"name"`
	DNSName      string               `json:"dnsName"`
	URL          string               `json:"url"`
	OS           string               `json:"os"`
	State        string               `json:"state"` // online | offline | unreachable
	FetchedAt    *time.Time           `json:"fetchedAt,omitempty"`
	Topology     json.RawMessage      `json:"topology,omitempty"`
	Metrics      json.RawMessage      `json:"metrics,omitempty"`
	RemoteGrants []grants.RemoteGrant `json:"remoteGrants"`
}

type RemoteClient struct {
	Peer  string
	ID    string
	Token string
	URL   string
}

type Collector struct {
	Self  string
	List  func(context.Context) ([]tailscale.Peer, error)
	Owner string
	Port  int
	Fetch func(ctx context.Context, url string) ([]byte, error) // nil → default HTTPS client
	DB    *sql.DB
	Now   func() time.Time // nil → time.Now
}

func (c *Collector) Views(ctx context.Context) ([]View, error) {
	if c == nil || c.List == nil {
		return []View{}, nil
	}
	rawPeers, err := c.List(ctx)
	if err != nil {
		return nil, err
	}

	owner := strings.TrimSpace(c.Owner)
	candidates := make([]tailscale.Peer, 0, len(rawPeers))
	for _, p := range rawPeers {
		dnsName := strings.TrimSuffix(strings.TrimSpace(p.DNSName), ".")
		if dnsName == "" || p.Tagged || owner == "" || p.OwnerLogin != owner {
			continue
		}
		p.DNSName = dnsName
		candidates = append(candidates, p)
		if len(candidates) == maxPeers {
			break
		}
	}

	fetchFn := c.Fetch
	if fetchFn == nil {
		fetchFn = defaultFetch
	}
	nowFn := c.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	type fetchResult struct {
		body    []byte
		metrics []byte
		valid   bool
	}
	results := make([]fetchResult, len(candidates))

	var wg sync.WaitGroup
	for i, p := range candidates {
		if !p.Online {
			continue
		}
		wg.Add(1)
		go func(idx int, dnsName string) {
			defer wg.Done()
			fetchCtx, cancel := context.WithTimeout(ctx, peerFetchTimeout)
			defer cancel()
			base := peerURL(dnsName, c.Port)
			body, err := fetchFn(fetchCtx, base+"/api/v1/topology")
			if err != nil || !validTopology(body) {
				return
			}
			res := fetchResult{body: body, valid: true}
			if hasPlugin(body, "monitor") {
				if mBody, err := fetchFn(fetchCtx, base+"/api/v1/metrics/snapshot"); err == nil && validJSONObject(mBody) {
					res.metrics = mBody
				}
			}
			results[idx] = res
		}(i, p.DNSName)
	}
	wg.Wait()

	now := nowFn().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	views := make([]View, 0, len(candidates))
	for i, p := range candidates {
		name, _, _ := strings.Cut(p.DNSName, ".")
		v := View{
			Name:         name,
			DNSName:      p.DNSName,
			URL:          peerURL(p.DNSName, c.Port),
			OS:           p.OS,
			RemoteGrants: []grants.RemoteGrant{},
		}

		if p.Online && results[i].valid {
			v.State = "online"
			fetchedAt := now
			v.FetchedAt = &fetchedAt
			v.Topology = json.RawMessage(results[i].body)
			if len(results[i].metrics) > 0 {
				v.Metrics = json.RawMessage(results[i].metrics)
			}
			v.RemoteGrants = remoteGrantsForSelf(results[i].body, c.Self)
			if c.DB != nil {
				if _, err := c.DB.ExecContext(ctx,
					`INSERT INTO peer_cache(dns_name, topology, fetched_at) VALUES(?, ?, ?)
					 ON CONFLICT(dns_name) DO UPDATE SET topology = excluded.topology, fetched_at = excluded.fetched_at`,
					p.DNSName, string(results[i].body), nowStr,
				); err != nil {
					return nil, err
				}
			}
			views = append(views, v)
			continue
		}

		if p.Online {
			v.State = "unreachable"
		} else {
			v.State = "offline"
		}

		if c.DB == nil {
			continue
		}
		var cachedTopo, cachedAtStr string
		err := c.DB.QueryRowContext(ctx, `SELECT topology, fetched_at FROM peer_cache WHERE dns_name = ?`, p.DNSName).Scan(&cachedTopo, &cachedAtStr)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		v.Topology = json.RawMessage(cachedTopo)
		v.RemoteGrants = remoteGrantsForSelf([]byte(cachedTopo), c.Self)
		if parsed, err := time.Parse(time.RFC3339Nano, cachedAtStr); err == nil {
			utc := parsed.UTC()
			v.FetchedAt = &utc
		}
		views = append(views, v)
	}

	slices.SortFunc(views, func(a, b View) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.DNSName, b.DNSName)
	})
	return views, nil
}

func (c *Collector) trustedCandidates(ctx context.Context) ([]tailscale.Peer, error) {
	if c == nil || c.List == nil {
		return nil, nil
	}
	rawPeers, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	owner := strings.TrimSpace(c.Owner)
	candidates := make([]tailscale.Peer, 0, len(rawPeers))
	for _, p := range rawPeers {
		dnsName := strings.TrimSuffix(strings.TrimSpace(p.DNSName), ".")
		if dnsName == "" || p.Tagged || owner == "" || p.OwnerLogin != owner {
			continue
		}
		p.DNSName = dnsName
		candidates = append(candidates, p)
		if len(candidates) == maxPeers {
			break
		}
	}
	return candidates, nil
}

func (c *Collector) checkTrustedPeer(ctx context.Context, peer string) error {
	if !grants.ValidPeerName(peer) {
		return ErrUnknownPeer
	}
	candidates, err := c.trustedCandidates(ctx)
	if err != nil {
		return err
	}
	for _, p := range candidates {
		if p.DNSName == peer {
			return nil
		}
	}
	return ErrUnknownPeer
}

func (c *Collector) MACs(ctx context.Context, dnsName string) ([]string, error) {
	if err := c.checkTrustedPeer(ctx, dnsName); err != nil {
		return nil, err
	}
	if c.DB == nil {
		return []string{}, nil
	}
	var cachedTopo string
	err := c.DB.QueryRowContext(ctx, `SELECT topology FROM peer_cache WHERE dns_name = ?`, dnsName).Scan(&cachedTopo)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var topo struct {
		Node struct {
			MACs []string `json:"macs"`
		} `json:"node"`
	}
	if err := json.Unmarshal([]byte(cachedTopo), &topo); err != nil {
		return []string{}, nil
	}
	if topo.Node.MACs == nil {
		return []string{}, nil
	}
	return topo.Node.MACs, nil
}

func (c *Collector) SetGrant(ctx context.Context, peer, agentID string, p ops.Policy) (grants.RemoteGrant, error) {
	if err := c.checkTrustedPeer(ctx, peer); err != nil {
		return grants.RemoteGrant{}, err
	}
	policy, err := ops.NormalizePolicy(p)
	if err != nil {
		return grants.RemoteGrant{}, err
	}
	reqBody, err := json.Marshal(struct {
		Policy ops.Policy `json:"policy"`
	}{Policy: policy})
	if err != nil {
		return grants.RemoteGrant{}, err
	}
	self := strings.TrimSuffix(strings.TrimSpace(c.Self), ".")
	target := peerURL(peer, c.Port) + "/api/v1/remote-grants/" + url.PathEscape(self) + "/" + url.PathEscape(agentID)
	status, respBody, err := c.do(ctx, http.MethodPut, target, reqBody)
	if err != nil {
		return grants.RemoteGrant{}, err
	}
	if status != http.StatusOK {
		return grants.RemoteGrant{}, fmt.Errorf("peer status %d", status)
	}
	var out grants.RemoteGrant
	if err := json.Unmarshal(respBody, &out); err != nil {
		return grants.RemoteGrant{}, err
	}
	return out, nil
}

func (c *Collector) DeleteGrant(ctx context.Context, peer, agentID string) error {
	if err := c.checkTrustedPeer(ctx, peer); err != nil {
		return err
	}
	self := strings.TrimSuffix(strings.TrimSpace(c.Self), ".")
	target := peerURL(peer, c.Port) + "/api/v1/remote-grants/" + url.PathEscape(self) + "/" + url.PathEscape(agentID)
	status, _, err := c.do(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return sql.ErrNoRows
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("peer status %d", status)
	}
	return nil
}

func (c *Collector) Clients(ctx context.Context, agentID string) []RemoteClient {
	if c == nil || c.DB == nil {
		return []RemoteClient{}
	}
	candidates, err := c.trustedCandidates(ctx)
	if err != nil {
		log.Printf("List peers for remote MCP clients: %v", err)
		return []RemoteClient{}
	}
	reqBody, err := json.Marshal(struct {
		AgentID string `json:"agentId"`
	}{AgentID: agentID})
	if err != nil {
		return []RemoteClient{}
	}
	out := []RemoteClient{}
	for _, p := range candidates {
		var cachedTopo string
		if err := c.DB.QueryRowContext(ctx, `SELECT topology FROM peer_cache WHERE dns_name = ?`, p.DNSName).Scan(&cachedTopo); err != nil {
			continue
		}
		hasGrant := false
		for _, g := range remoteGrantsForSelf([]byte(cachedTopo), c.Self) {
			if g.AgentID == agentID {
				hasGrant = true
				break
			}
		}
		if !hasGrant {
			continue
		}
		target := peerURL(p.DNSName, c.Port) + "/api/v1/remote-clients"
		status, respBody, err := c.do(ctx, http.MethodPost, target, reqBody)
		if err != nil || status != http.StatusCreated {
			log.Printf("Request remote MCP client from %s: status=%d err=%v", p.DNSName, status, err)
			continue
		}
		var created struct {
			ID    string `json:"id"`
			Token string `json:"token"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(respBody, &created); err != nil || created.ID == "" || created.Token == "" || created.URL == "" {
			log.Printf("Decode remote MCP client from %s: %v", p.DNSName, err)
			continue
		}
		out = append(out, RemoteClient{
			Peer:  p.DNSName,
			ID:    created.ID,
			Token: created.Token,
			URL:   created.URL,
		})
	}
	return out
}

func (c *Collector) Release(ctx context.Context, rc RemoteClient) error {
	if c == nil || !grants.ValidPeerName(rc.Peer) || rc.ID == "" {
		return ErrUnknownPeer
	}
	target := peerURL(rc.Peer, c.Port) + "/api/v1/remote-clients/" + url.PathEscape(rc.ID)
	status, _, err := c.do(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusNotFound {
		return fmt.Errorf("peer status %d", status)
	}
	return nil
}

func (c *Collector) do(ctx context.Context, method, target string, body []byte) (int, []byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, peerFetchTimeout)
	defer cancel()

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, target, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if method != http.MethodGet {
		if u, err := url.Parse(target); err == nil {
			req.Header.Set("Origin", u.Scheme+"://"+u.Host)
		}
	}

	client := *httpClient
	if client.Timeout <= 0 {
		client.Timeout = peerFetchTimeout
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if len(respBody) > maxResponseBytes {
		return resp.StatusCode, nil, errors.New("peer response exceeds 1 MiB")
	}
	return resp.StatusCode, respBody, nil
}

func remoteGrantsForSelf(raw []byte, self string) []grants.RemoteGrant {
	out := []grants.RemoteGrant{}
	self = strings.TrimSuffix(strings.TrimSpace(self), ".")
	if self == "" || len(raw) == 0 {
		return out
	}
	var topo struct {
		RemoteGrants []grants.RemoteGrant `json:"remoteGrants"`
	}
	if err := json.Unmarshal(raw, &topo); err != nil {
		return out
	}
	for _, g := range topo.RemoteGrants {
		if g.Peer == self {
			out = append(out, g)
		}
	}
	return out
}

func peerURL(dnsName string, port int) string {
	return "https://" + net.JoinHostPort(dnsName, strconv.Itoa(port))
}

func validTopology(raw []byte) bool {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return false
	}
	assistantsRaw, ok := obj["assistants"]
	if !ok {
		return false
	}
	var assistants []json.RawMessage
	if err := json.Unmarshal(assistantsRaw, &assistants); err != nil || assistants == nil {
		return false
	}
	return true
}

func hasPlugin(raw []byte, want string) bool {
	var topo struct {
		Node struct {
			Plugins []string `json:"plugins"`
		} `json:"node"`
	}
	if err := json.Unmarshal(raw, &topo); err != nil {
		return false
	}
	return slices.Contains(topo.Node.Plugins, want)
}

func validJSONObject(raw []byte) bool {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return false
	}
	return true
}

func defaultFetch(ctx context.Context, target string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	client := *httpClient
	if client.Timeout <= 0 {
		client.Timeout = peerFetchTimeout
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("peer status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTopologyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxTopologyBytes {
		return nil, errors.New("peer topology response exceeds 4 MiB")
	}
	return body, nil
}
