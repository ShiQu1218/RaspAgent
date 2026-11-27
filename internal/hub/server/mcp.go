package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agentclient"
	"github.com/ShiQu1218/RaspAgent/internal/hub/capture"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/hid"
	"github.com/ShiQu1218/RaspAgent/internal/hub/metrics"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpExecutor struct {
	deps Deps
	repo engines.Repository
}

func arg(r ops.Request, key string) string { v, _ := r.Params[key].(string); return v }
func (e *mcpExecutor) host(ctx context.Context, target string) (enginehost.Host, error) {
	if h := e.deps.EngineHosts[target]; h != nil {
		return h, nil
	}
	if target != "pc" {
		return nil, errors.New("engine host unavailable")
	}
	base, token, err := pairedCredentials(ctx, e.deps)
	if err != nil {
		return nil, err
	}
	return enginehost.NewAgentHost(base, token)
}
func (e *mcpExecutor) prepare(ctx context.Context, r ops.Request) (ops.Request, error) {
	if strings.HasPrefix(r.Op, "engine_") && r.Op != "engine_list" {
		var d engines.Definition
		if r.Op == "engine_upsert" {
			raw, err := json.Marshal(r.Params)
			if err != nil {
				return r, err
			}
			if err := json.Unmarshal(raw, &d); err != nil {
				return r, err
			}
			if err := engines.Validate(d); err != nil {
				return r, err
			}
			if d.ID == "" {
				d.ID = rand.Text()
				r.Params["id"] = d.ID
				r.Params["create"] = true
			}
		} else {
			var err error
			d, err = e.repo.Get(ctx, arg(r, "id"))
			if err != nil {
				return r, err
			}
		}
		r.Target = d.Host
		if r.Op == "engine_start" || r.Op == "engine_stop" {
			r.Params["start"], r.Params["stop"] = d.Start, d.Stop
		}
		r.Params["definition"] = d
	}
	if strings.HasPrefix(r.Op, "files_") {
		if r.Op != "files_list" && (arg(r, "share") == "" || arg(r, "path") == "") {
			return r, errors.New("share and file path are required")
		}
		if r.Op == "files_upload" || r.Op == "files_overwrite" {
			data, err := base64.StdEncoding.DecodeString(arg(r, "content"))
			if err != nil || len(data) > 1<<20 {
				return r, errors.New("content must be base64 encoding of at most 1 MiB")
			}
		}
	}
	if strings.HasPrefix(r.Op, "hid_") {
		h := e.deps.hid
		if h == nil {
			return r, errors.New("HID refused: hid_disabled")
		}
		h.mu.RLock()
		status, code, _ := h.gateLocked(computerID(e.deps), true)
		h.mu.RUnlock()
		if status != 0 {
			return r, errors.New("HID refused: " + code)
		}
	}
	return r, nil
}
func (e *mcpExecutor) runPower(ctx context.Context, r ops.Request) (any, error) {
	if e.deps.Power == nil {
		return nil, errors.New("power manager unavailable")
	}
	ctx = power.WithRequest(ctx, r)
	switch r.Op {
	case "pc_wake":
		return nil, e.deps.Power.Wake(ctx)
	case "pc_shutdown":
		return nil, e.deps.Power.Shutdown(ctx)
	case "pc_reboot":
		return nil, e.deps.Power.Reboot(ctx)
	}
	return nil, ops.ErrDenied
}
func (e *mcpExecutor) execute(ctx context.Context, r ops.Request) (any, error) {
	switch r.Op {
	case "hid_mouse":
		h := e.deps.hid
		h.mu.RLock()
		status, code, _ := h.gateLocked(computerID(e.deps), true)
		h.mu.RUnlock()
		if status != 0 {
			return nil, errors.New("HID refused: " + code)
		}
		raw, err := json.Marshal(r.Params)
		if err != nil {
			return nil, hid.ErrInvalidInput
		}
		var act hid.MouseAction
		if err := json.Unmarshal(raw, &act); err != nil {
			return nil, hid.ErrInvalidInput
		}
		if err := h.service.Mouse(ctx, act); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "hid_key":
		h := e.deps.hid
		h.mu.RLock()
		status, code, _ := h.gateLocked(computerID(e.deps), true)
		h.mu.RUnlock()
		if status != 0 {
			return nil, errors.New("HID refused: " + code)
		}
		raw, err := json.Marshal(r.Params)
		if err != nil {
			return nil, hid.ErrInvalidInput
		}
		var payload struct {
			Steps []hid.KeyStep `json:"steps"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, hid.ErrInvalidInput
		}
		err = h.service.Key(ctx, payload.Steps)
		// During cold boot (pc.state == waking), USB HID may take 5-20s to enumerate during POST.
		if (errors.Is(err, hid.ErrNoResponse) || errors.Is(err, hid.ErrDisconnected)) && e.deps.Power != nil && e.deps.Power.Status().State == api.Waking {
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(300 * time.Millisecond):
				}
				err = h.service.Key(ctx, payload.Steps)
				if !errors.Is(err, hid.ErrNoResponse) && !errors.Is(err, hid.ErrDisconnected) {
					break
				}
			}
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "screen_capture":
		c := e.deps.capture
		captureOnce := func() (capture.Result, error) {
			c.mu.RLock()
			defer c.mu.RUnlock()
			return c.frame(ctx, computerID(e.deps))
		}
		frame, err := captureOnce()
		// During cold boot (pc.state == waking), GPU HDMI output may take 5-20s to appear.
		if err == nil && frame.State == "no_signal" && e.deps.Power != nil && e.deps.Power.Status().State == api.Waking {
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
				}
				frame, err = captureOnce()
				if err != nil || frame.State != "no_signal" {
					break
				}
			}
		}
		if err != nil {
			return nil, errors.New("Screen capture refused: " + frame.State)
		}
		if frame.State == "no_signal" {
			return nil, errors.New("The PC has no HDMI output yet; during boot HDMI can take 10-20s—retry screen_capture in a few seconds")
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: frame.JPEG, MIMEType: "image/jpeg"}}}, nil
	case "system_status":
		pc := api.PcStatus{State: api.Unpaired, Since: time.Now().UTC()}
		if e.deps.Power != nil {
			pc = e.deps.Power.Status()
		}
		if h := e.deps.hid; h != nil {
			h.mu.RLock()
			enabled := h.settings.Enabled && h.settings.ComputerId != nil && *h.settings.ComputerId == computerID(e.deps)
			h.mu.RUnlock()
			if enabled {
				return map[string]any{
					"pc":         pc,
					"hubVersion": e.deps.Version,
					"hidState":   h.service.Status(ctx).State,
				}, nil
			}
		}
		return api.Status{Pc: pc, HubVersion: e.deps.Version}, nil
	case "metrics_get":
		pi, err := metrics.CollectPi(ctx)
		if err != nil {
			return nil, err
		}
		base, token, err := pairedCredentials(ctx, e.deps)
		var pc metrics.Snapshot
		if err == nil {
			pc, err = agentclient.New(base, token).Metrics(ctx)
		}
		pc.Stale = err != nil
		raw, err := metrics.MarshalEvent(metrics.Event{CollectedAt: time.Now().UTC(), Pi: pi, PC: pc})
		return json.RawMessage(raw), err
	case "engine_list":
		return e.repo.List(ctx)
	case "command_run":
		h, err := e.host(ctx, r.Target)
		if err != nil {
			return nil, err
		}
		return h.RunCommand(ctx, arg(r, "command"), 120*time.Second)
	case "engine_upsert", "engine_delete", "engine_start", "engine_stop":
		return e.engine(ctx, r)
	case "files_list", "files_read", "files_upload", "files_overwrite", "files_delete":
		return e.file(ctx, r)
	}
	return nil, ops.ErrDenied
}
func (e *mcpExecutor) engine(ctx context.Context, r ops.Request) (any, error) {
	d, ok := r.Params["definition"].(engines.Definition)
	if !ok {
		return nil, errors.New("engine definition missing")
	}
	create, _ := r.Params["create"].(bool)
	if !create {
		current, err := e.repo.Get(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		if r.Op != "engine_upsert" && current != d {
			return nil, errors.New("engine changed during authorization; retry")
		}
		if r.Op == "engine_upsert" && current.Host != d.Host {
			h, err := e.host(ctx, current.Host)
			if err != nil {
				return nil, err
			}
			status, err := h.Status(ctx, d.ID)
			if err != nil {
				return nil, err
			}
			if status.State != "stopped" && status.State != "failed" {
				return nil, errors.New("stop the engine before changing its host")
			}
		}
	}
	if r.Op == "engine_upsert" && create {
		return d, e.repo.Save(ctx, d, true)
	}
	h, err := e.host(ctx, d.Host)
	if err != nil {
		return nil, err
	}
	switch r.Op {
	case "engine_upsert", "engine_delete":
		status, err := h.Status(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		if status.State != "stopped" && status.State != "failed" {
			return nil, errors.New("stop the engine before changing its configuration")
		}
		if r.Op == "engine_delete" {
			return nil, e.repo.Delete(ctx, d.ID)
		}
		return d, e.repo.Save(ctx, d, false)
	case "engine_start":
		return nil, h.Start(ctx, d)
	case "engine_stop":
		return nil, h.Stop(ctx, d.ID)
	}
	return nil, ops.ErrDenied
}

var mcpFileHTTP = &http.Client{
	Timeout:       120 * time.Second,
	Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, ResponseHeaderTimeout: 15 * time.Second, IdleConnTimeout: 60 * time.Second, MaxResponseHeaderBytes: 65536},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (e *mcpExecutor) file(ctx context.Context, r ops.Request) (any, error) {
	if r.Op == "files_list" && arg(r, "share") == "" {
		var raw string
		err := e.deps.Store.DB.QueryRowContext(ctx, "SELECT settings FROM file_shares WHERE id=?", computerID(e.deps)).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return []api.Share{}, nil
		}
		if err != nil {
			return nil, err
		}
		var shares []api.Share
		err = json.Unmarshal([]byte(raw), &shares)
		return shares, err
	}
	base, token, err := pairedCredentials(ctx, e.deps)
	if err != nil {
		return nil, err
	}
	if err := agentproto.ValidateURL(base); err != nil {
		return nil, err
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	method := http.MethodGet
	u.Path = "/files/content"
	query := url.Values{"share": {arg(r, "share")}, "path": {arg(r, "path")}}
	var body io.Reader
	switch r.Op {
	case "files_list":
		u.Path = "/files"
	case "files_upload", "files_overwrite":
		method = http.MethodPut
		data, err := base64.StdEncoding.DecodeString(arg(r, "content"))
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
		if r.Op == "files_overwrite" {
			query.Set("overwrite", "true")
		}
	case "files_delete":
		method = http.MethodDelete
	}
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := mcpFileHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("Agent rejected file operation")
	}
	// shortcut: MCP inline file content is capped at 1 MiB; use streaming resources for larger MCP transfers.
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, errors.New("MCP inline file response exceeds 1 MiB")
	}
	if r.Op == "files_read" {
		return map[string]string{"content": base64.StdEncoding.EncodeToString(data)}, nil
	}
	if r.Op == "files_list" {
		var value any
		err := json.Unmarshal(data, &value)
		return value, err
	}
	return map[string]bool{"success": true}, nil
}
