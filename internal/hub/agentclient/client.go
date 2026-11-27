package agentclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/hub/metrics"
)

type Client struct {
	baseURL, token string
	http           *http.Client
}

func New(baseURL, token string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{strings.TrimRight(baseURL, "/"), token, &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *Client) request(ctx context.Context, method, path string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(r)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, fmt.Errorf("Agent returned HTTP %d", res.StatusCode)
	}
	return res, nil
}
func (c *Client) Health(ctx context.Context) (agentproto.Health, error) {
	var h agentproto.Health
	res, err := c.request(ctx, "GET", "/health")
	if err != nil {
		return h, err
	}
	defer res.Body.Close()
	d := json.NewDecoder(io.LimitReader(res.Body, 65536))
	if err := d.Decode(&h); err != nil {
		return h, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return h, fmt.Errorf("invalid Agent health response")
	}
	return h, nil
}
func (c *Client) power(ctx context.Context, path string) error {
	res, err := c.request(ctx, "POST", path)
	if err != nil {
		return err
	}
	return res.Body.Close()
}
func (c *Client) Shutdown(ctx context.Context) error { return c.power(ctx, "/shutdown") }
func (c *Client) Reboot(ctx context.Context) error   { return c.power(ctx, "/reboot") }
func (c *Client) Sleep(ctx context.Context) error    { return c.power(ctx, "/sleep") }
func (c *Client) Lock(ctx context.Context) error     { return c.power(ctx, "/lock") }

func (c *Client) Metrics(ctx context.Context) (metrics.Snapshot, error) {
	var snapshot metrics.Snapshot
	res, err := c.request(ctx, "GET", "/metrics")
	if err != nil {
		return snapshot, err
	}
	defer res.Body.Close()
	d := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if err := d.Decode(&snapshot); err != nil {
		return snapshot, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return snapshot, fmt.Errorf("invalid Agent metrics response")
	}
	if snapshot.CPU == nil || snapshot.Memory == nil {
		return snapshot, fmt.Errorf("incomplete Agent metrics response")
	}
	if *snapshot.CPU < 0 || *snapshot.CPU > 100 || snapshot.Memory.Used > snapshot.Memory.Total {
		return snapshot, fmt.Errorf("invalid Agent CPU or memory metrics")
	}
	if len(snapshot.Apps) > 10 {
		return snapshot, fmt.Errorf("too many Agent process metrics")
	}
	for _, app := range snapshot.Apps {
		if app.Name == "" || len(app.Name) > 260 || app.Processes < 1 || app.CPUPercent < 0 || app.CPUPercent > 100 {
			return snapshot, fmt.Errorf("invalid Agent process metrics")
		}
		if app.GPUPercent != nil && (*app.GPUPercent < 0 || *app.GPUPercent > 100) {
			return snapshot, fmt.Errorf("invalid Agent process metrics")
		}
	}
	return snapshot, nil
}
