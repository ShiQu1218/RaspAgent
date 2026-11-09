package peers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

const (
	maxPeers         = 64
	peerFetchTimeout = 3 * time.Second
	maxTopologyBytes = 4 << 20
)

var httpClient = &http.Client{
	Timeout: peerFetchTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type View struct {
	Name      string          `json:"name"`
	DNSName   string          `json:"dnsName"`
	URL       string          `json:"url"`
	OS        string          `json:"os"`
	State     string          `json:"state"` // online | offline | unreachable
	FetchedAt *time.Time      `json:"fetchedAt,omitempty"`
	Topology  json.RawMessage `json:"topology,omitempty"`
}

type Collector struct {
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
		body  []byte
		valid bool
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
			target := peerURL(dnsName, c.Port) + "/api/v1/topology"
			body, err := fetchFn(fetchCtx, target)
			if err != nil || !validTopology(body) {
				return
			}
			results[idx] = fetchResult{body: body, valid: true}
		}(i, p.DNSName)
	}
	wg.Wait()

	now := nowFn().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	views := make([]View, 0, len(candidates))
	for i, p := range candidates {
		name, _, _ := strings.Cut(p.DNSName, ".")
		v := View{
			Name:    name,
			DNSName: p.DNSName,
			URL:     peerURL(p.DNSName, c.Port),
			OS:      p.OS,
		}

		if p.Online && results[i].valid {
			v.State = "online"
			fetchedAt := now
			v.FetchedAt = &fetchedAt
			v.Topology = json.RawMessage(results[i].body)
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
